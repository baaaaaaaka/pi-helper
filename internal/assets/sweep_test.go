package assets

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAcquireRejectsIncompleteExtraction(t *testing.T) {
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	entry, err := w.Create("release/program")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("original executable")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(archive.Bytes())
	}))
	defer server.Close()
	asset := downloadAsset(server.URL, archive.Bytes())
	asset.Format = FormatZip
	m := New(t.TempDir(), server.Client())
	ref, err := m.Acquire(t.Context(), asset)
	if err != nil {
		t.Fatal(err)
	}
	defer ref.Close()
	if err := os.Truncate(filepath.Join(ref.Path, "program"), 1); err != nil {
		t.Fatal(err)
	}
	bad, err := m.Acquire(t.Context(), asset)
	if bad != nil {
		bad.Close()
	}
	if KindOf(err) != Checksum {
		t.Fatalf("damaged extraction handed out: %v", err)
	}
	if err := ref.Close(); err != nil {
		t.Fatal(err)
	}
	resume := filepath.Join(m.root, "work", asset.ID(), "resume")
	if err := os.WriteFile(resume, archive.Bytes()[:8], 0600); err != nil {
		t.Fatal(err)
	}
	server.Close()
	repaired, err := m.Acquire(t.Context(), asset)
	if err != nil {
		t.Fatalf("repair could not reuse the verified archive offline: %v", err)
	}
	defer repaired.Close()
	got, err := os.ReadFile(filepath.Join(repaired.Path, "program"))
	if err != nil || string(got) != "original executable" {
		t.Fatalf("repaired extraction: %q, %v", got, err)
	}
}

func TestCollectPrunesAbandonedStagesForKeptPin(t *testing.T) {
	m := New(t.TempDir(), nil)
	id := downloadAsset("https://example.test/asset", []byte("data")).ID()
	work := filepath.Join(m.root, "work", id)
	stage := filepath.Join(work, "partial-abandoned")
	if err := os.MkdirAll(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	resume := filepath.Join(work, "resume")
	if err := os.WriteFile(resume, []byte("prefix"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Collect([]string{id}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("abandoned stage remains: %v", err)
	}
	if _, err := os.Stat(resume); err != nil {
		t.Fatalf("published resume prefix was lost: %v", err)
	}
}

func TestAcquireRepairsLostExecuteBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix execute bit")
	}
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	header := &zip.FileHeader{Name: "release/program"}
	header.SetMode(0700)
	entry, err := w.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("executable")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(archive.Bytes())
	}))
	t.Cleanup(server.Close)
	asset := downloadAsset(server.URL, archive.Bytes())
	asset.Format = FormatZip
	m := New(t.TempDir(), server.Client())
	ref, err := m.Acquire(t.Context(), asset)
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(ref.Path, "program")
	if err := ref.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(program, 0600); err != nil {
		t.Fatal(err)
	}
	server.Close()
	repaired, err := m.Acquire(t.Context(), asset)
	if err != nil {
		t.Fatal(err)
	}
	defer repaired.Close()
	info, err := os.Stat(program)
	if err != nil || info.Mode().Perm()&0100 == 0 {
		t.Fatalf("program still lacks owner execute permission: %v, %v", info, err)
	}
}
