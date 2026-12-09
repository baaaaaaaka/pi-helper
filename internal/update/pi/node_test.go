package pi

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
)

func TestPrivateNodeFallback(t *testing.T) {
	root := t.TempDir()
	data := nodeArchive(t)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(data)
	}))
	defer s.Close()
	pin := assets.Asset{URL: s.URL, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Format: assets.FormatTarGz}
	node := filepath.Join(root, "old-node")
	n := NodeResolver{SystemNode: node, PrivatePin: &pin, Assets: assets.New(root, s.Client()),
		Version: func(_ context.Context, file string) (string, error) {
			if file == node {
				return "v22.18.9", nil
			}
			if _, err := os.Stat(file); err != nil {
				return "", err
			}
			return "v22.19.0", nil
		}}
	r, err := n.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	if r.Node == node || r.ref == nil {
		t.Fatalf("fallback did not retain private Node: %+v", r)
	}
	if err := n.Assets.Collect(nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(r.NPM); err != nil || string(got) != "fixture" {
		t.Fatalf("private npm: %q, %v", got, err)
	}
}

func TestPrivateNodeAndPiInstallProgress(t *testing.T) {
	root := t.TempDir()
	data := nodeArchive(t)
	var progress bytes.Buffer
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(data)
	}))
	defer s.Close()
	pin := assets.Asset{URL: s.URL, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Format: assets.FormatTarGz}
	m := Manager{Root: root, NPM: &fakeNPM{}, Progress: &progress,
		Node: NodeResolver{
			SystemNode: "old-node", PrivatePin: &pin,
			Assets: assets.New(filepath.Join(root, "assets"), s.Client()).WithProgress(&progress, "managed Node.js"),
			Version: func(_ context.Context, node string) (string, error) {
				if node == "old-node" {
					return "v22.18.9", nil
				}
				return "v22.21.1", nil
			},
		}}
	publish(t, &m, "1.8.0")
	host := s.Listener.Addr().(*net.TCPAddr).IP.String()
	want := []string{
		"Downloading managed Node.js from " + host + "...", "Downloading managed Node.js... 100%",
		"Extracting managed Node.js...", "Installed managed Node.js.",
		"Installing Pi 1.8.0 with npm...", "Installed Pi 1.8.0.",
	}
	for _, line := range strings.Split(progress.String(), "\n") {
		if len(want) > 0 && line == want[0] {
			want = want[1:]
		}
	}
	if len(want) != 0 || strings.Contains(progress.String(), "\r") {
		t.Fatalf("missing ordered, newline-delimited progress %v in:\n%s", want, &progress)
	}
	progress.Reset()
	publish(t, &m, "1.8.0")
	if progress.Len() != 0 {
		t.Fatalf("cached install reported progress:\n%s", &progress)
	}
}

func nodeArchive(t *testing.T) []byte {
	t.Helper()
	const data = "fixture"
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	node, npm := distributionPaths("node-release", runtime.GOOS)
	for _, name := range []string{node, npm} {
		h := &tar.Header{Name: filepath.ToSlash(name), Mode: 0755, Size: int64(len(data))}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestNodeMinimum(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{{"v22.18.9", false}, {"v22.19.0-rc.0", false}, {"v22.19.0", true}, {"v23.0.0", true}, {"bad", false}} {
		n := NodeResolver{Version: func(context.Context, string) (string, error) { return c.version, nil }}
		if err := n.checkVersion(t.Context(), "node"); (err == nil) != c.want {
			t.Fatalf("Node %s: %v", c.version, err)
		}
	}
}
