package assets_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
)

const (
	assetCrashRoot = "PIH_M13_TEST_ASSET_CRASH_ROOT"
	assetCrashURL  = "PIH_M13_TEST_ASSET_CRASH_URL"
	crashData      = "complete private download"
)

func TestAssetKilledBeforePublication(t *testing.T) {
	if root := os.Getenv(assetCrashRoot); root != "" {
		crashAssetWriter(t, root)
		return
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, crashData)
	}))
	defer s.Close()
	root := t.TempDir()
	a := pin(s.URL, crashData)
	killAssetWriter(t, root, s.URL)
	published := filepath.Join(root, "objects", a.ID())
	if _, err := os.Stat(published); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("killed writer published an object: %v", err)
	}
	m := assets.New(root, s.Client())
	if err := m.Collect(nil); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "work", a.ID())
	if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned work survived collection: %v", err)
	}
	ref := acquireAsset(t, m, a)
	if got, err := os.ReadFile(ref.Path); err != nil || string(got) != crashData {
		t.Fatalf("recovered payload: %q, %v", got, err)
	}
}

type publicationBarrier struct{ io.ReadCloser }

func (b publicationBarrier) Close() error {
	if err := b.ReadCloser.Close(); err != nil {
		return err
	}
	if _, err := os.Stdout.Write([]byte{1}); err != nil {
		return err
	}
	var ready [1]byte
	_, err := io.ReadFull(os.Stdin, ready[:])
	return err
}

func crashAssetWriter(t *testing.T, root string) {
	t.Helper()
	client := httpFunc(func(req *http.Request) (*http.Response, error) {
		resp, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
		if err == nil {
			resp.Body = publicationBarrier{resp.Body}
		}
		return resp, err
	})
	acquireAsset(t, assets.New(root, client), pin(os.Getenv(assetCrashURL), crashData))
	t.Fatal("writer passed the kill barrier")
}

func killAssetWriter(t *testing.T, root, url string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "-test.run=^TestAssetKilledBeforePublication$")
	cmd.Env = append(cmd.Environ(), assetCrashRoot+"="+root, assetCrashURL+"="+url)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var ready [1]byte
	_, readErr := io.ReadFull(out, ready[:])
	killErr := cmd.Process.Kill()
	var exit *exec.ExitError
	if waitErr := cmd.Wait(); readErr != nil || ready[0] != 1 || killErr != nil || !errors.As(waitErr, &exit) {
		t.Fatalf("writer did not reach kill barrier: %v, %v, %v", readErr, killErr, waitErr)
	}
}
