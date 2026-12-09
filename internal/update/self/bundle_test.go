package self

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestReleaseBundleInstallsValidatedCompanionFiles(t *testing.T) {
	const tag = "v1.2.3"
	const name = "pih_runtime_1.2.3.tar.gz"
	const binary = "pih_1.2.3_linux_amd64"
	buf := makeBundle(t, []string{
		"node/pi-launcher/src/main.ts", "node/pih-control/src/egress-preload.ts",
		"node/pih-host/src/main.ts", "node/pih-bridge/package.json",
		"node/pih-bridge/src/identity.ts", "node/pih-bridge/src/index.ts",
	})
	digest := fmt.Sprintf("%x", sha256.Sum256(buf))
	source := ReleaseSource{Repo: "owner/name", Client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		switch filepath.Base(r.URL.Path) {
		case "checksums.txt":
			return releaseResponse(digest + "  " + name + "\n"), nil
		case name:
			return releaseResponse(string(buf)), nil
		default:
			t.Fatalf("unexpected URL %s", r.URL)
			return nil, nil
		}
	})}}
	root := t.TempDir()
	bundle, err := source.DownloadBundle(t.Context(), AutoUpdateCandidate{TagName: tag, Asset: binary}, root)
	if err != nil || bundle.Digest != digest {
		t.Fatalf("download = %+v, %v", bundle, err)
	}
	store := Store{Root: root, GOOS: "linux"}
	if err := store.InstallBundle(t.Context(), tag, bundle.Path); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(VersionPath(root, tag, "linux")), "node")
	if err := checkBundle(dir); err != nil {
		t.Fatal(err)
	}
	if err := store.InstallBundle(t.Context(), tag, bundle.Path); err != nil {
		t.Fatalf("retry with the same release archive: %v", err)
	}
	other := filepath.Join(root, "different.tar.gz")
	if err := os.WriteFile(other, makeBundle(t, []string{"node/other"}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.InstallBundle(t.Context(), tag, other); err == nil {
		t.Fatal("reused a staged bundle with a different archive digest")
	}
}

func TestInvalidReleaseBundleDoesNotPublish(t *testing.T) {
	for _, name := range []string{"node/../escape", "node/pi-launcher/src/main.ts"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			archive := filepath.Join(root, "bundle.tar.gz")
			if err := os.WriteFile(archive, makeBundle(t, []string{name}), 0o600); err != nil {
				t.Fatal(err)
			}
			store := Store{Root: root, GOOS: "linux"}
			if err := store.InstallBundle(t.Context(), "1.2.3", archive); err == nil {
				t.Fatal("installed an invalid runtime bundle")
			}
			if _, err := os.Stat(filepath.Join(root, "versions", "v1.2.3", "node")); !os.IsNotExist(err) {
				t.Fatalf("invalid bundle publication: %v", err)
			}
		})
	}
}

func makeBundle(t *testing.T, names []string) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	archive := tar.NewWriter(gz)
	for _, name := range names {
		if err := archive.WriteHeader(&tar.Header{Name: name, Size: 1, Mode: 0o600, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestInstallGitArchiveFromReleaseTag(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "runtime.tar.gz")
	cmd := exec.CommandContext(t.Context(), "git", "-C", "../../..", "archive", "--format=tar.gz", "-o", archive, "HEAD",
		"node/pi-launcher/src", "node/pih-control/src", "node/pih-host/src", "node/pih-bridge/package.json", "node/pih-bridge/src")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build release archive: %v\n%s", err, out)
	}
	store := Store{Root: root, GOOS: "linux"}
	if err := store.InstallBundle(t.Context(), "1.2.3", archive); err != nil {
		t.Fatal(err)
	}
}
