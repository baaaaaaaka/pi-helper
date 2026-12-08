package assets_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
)

func pin(url, data string) assets.Asset {
	return assets.Asset{URL: url, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(data))),
		Size: int64(len(data)), Format: assets.FormatFile}
}

func TestConcurrentWritersAndCollection(t *testing.T) {
	const data = "pinned artifact"
	root := t.TempDir()
	entered, release := make(chan struct{}, 2), make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		fmt.Fprint(w, data)
	}))
	defer s.Close()
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	a := pin(s.URL, data)
	type result struct {
		ref *assets.Reference
		err error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			ref, err := assets.New(root, s.Client()).Acquire(t.Context(), a)
			results <- result{ref, err}
		}()
	}
	for range 2 {
		select {
		case <-entered:
		case got := <-results:
			t.Fatalf("writer returned before both downloads began: %v", got.err)
		}
	}
	stages, err := os.ReadDir(filepath.Join(root, "work", a.ID()))
	if err != nil || len(stages) != 2 {
		t.Fatalf("private stages: %v, %v", stages, err)
	}
	m := assets.New(root, s.Client())
	if err := m.Collect(nil); err != nil {
		t.Fatal(err)
	}
	close(release)
	released = true
	refs := make([]*assets.Reference, 0, 2)
	for range 2 {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
		t.Cleanup(func() { got.ref.Close() })
		refs = append(refs, got.ref)
	}
	verifyCollection(t, m, refs)
}

func verifyCollection(t *testing.T, m *assets.Manager, refs []*assets.Reference) {
	t.Helper()
	if refs[0].Path != refs[1].Path {
		t.Fatal("writers published different paths")
	}
	collectPinnedAsset(t, m, refs[0].Path)
	for _, ref := range refs {
		if err := ref.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Collect(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(refs[0].Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unreferenced asset survived collection: %v", err)
	}
}

func collectPinnedAsset(t *testing.T, m *assets.Manager, path string) {
	t.Helper()
	if err := m.Collect(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("collected a live asset: %v", err)
	}
}

type httpFunc func(*http.Request) (*http.Response, error)

func (f httpFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
	read   bool
}

func (b *cancelBody) Read(p []byte) (int, error) {
	if b.read {
		b.cancel()
		return 0, context.Canceled
	}
	n, err := io.ReadFull(b.ReadCloser, p[:100])
	b.read = true
	return n, err
}

func TestDownloadCancellationResumesAcrossManagersAndWarmCacheIsReadOnly(t *testing.T) {
	data := strings.Repeat("GGUF voice", 10_000)
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			fmt.Fprint(w, data[:100])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if r.Header.Get("Range") != "bytes=100-" {
			t.Errorf("restart lost prefix: %q", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 100-%d/%d", len(data)-1, len(data)))
		w.Header().Set("Content-Length", fmt.Sprint(len(data)-100))
		w.WriteHeader(206)
		fmt.Fprint(w, data[100:])
	}))
	defer s.Close()
	root := t.TempDir()
	a := pin(s.URL, data)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := httpFunc(func(req *http.Request) (*http.Response, error) {
		resp, err := s.Client().Do(req)
		if err == nil {
			resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
		}
		return resp, err
	})
	if _, err := assets.New(root, client).Acquire(ctx, a); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	part := filepath.Join(root, "work", a.ID(), "resume")
	st, err := os.Stat(part)
	if err != nil || st.Size() != 100 {
		t.Fatalf("partial not kept: %v %v", st, err)
	}
	ref := acquireAsset(t, assets.New(root, s.Client()), a)
	before, err := os.Stat(ref.Path)
	if err != nil {
		t.Fatal(err)
	}
	warm := acquireAsset(t, assets.New(root, s.Client()), a)
	after, err := os.Stat(warm.Path)
	if err != nil || hits.Load() != 2 || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("warm cache downloaded or rewrote its payload: %v", err)
	}
}

func TestAssetRollbackAndFailureKinds(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "valid")
	}))
	defer s.Close()
	root := t.TempDir()
	m := assets.New(root, s.Client())
	old := pin(s.URL, "valid")
	ref := acquireAsset(t, m, old)
	for _, c := range []struct {
		manager *assets.Manager
		pin     assets.Asset
		want    assets.Kind
	}{
		{m, pin(s.URL, "wrong"), assets.Checksum},
		{m, pin("file:///bad", "wrong"), assets.Unsupported},
		{assets.New(ref.Path, s.Client()), old, assets.Disk},
	} {
		if _, err := c.manager.Acquire(t.Context(), c.pin); assets.KindOf(err) != c.want {
			t.Fatalf("error %v, want %s", err, c.want)
		}
	}
	if rollback := acquireAsset(t, m, old); rollback.Path != ref.Path {
		t.Fatalf("rollback: got %s, want %s", rollback.Path, ref.Path)
	}
	if err := m.Collect([]string{old.ID()}); err != nil {
		t.Fatal(err)
	}
}

func acquireAsset(t *testing.T, m *assets.Manager, a assets.Asset) *assets.Reference {
	t.Helper()
	ref, err := m.Acquire(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ref.Close(); err != nil {
			t.Error(err)
		}
	})
	return ref
}

func TestDownloadSlowSourceYieldsWithPrefix(t *testing.T) {
	data := strings.Repeat("voice", 200)
	var slowHits atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		slowHits.Add(1)
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		fmt.Fprint(w, data[:100])
		w.(http.Flusher).Flush()
	}))
	defer slow.Close()
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=100-" {
			t.Errorf("prefix lost: %q", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 100-%d/%d", len(data)-1, len(data)))
		w.Header().Set("Content-Length", fmt.Sprint(len(data)-100))
		w.WriteHeader(206)
		fmt.Fprint(w, data[100:])
	}))
	defer fast.Close()
	a := pin(slow.URL, data)
	a.Mirrors = []string{fast.URL}
	m := assets.New(t.TempDir(), slow.Client())
	acquireAsset(t, m, a)
	if slowHits.Load() != 1 {
		t.Fatal("slow source retried before mirror")
	}
}
