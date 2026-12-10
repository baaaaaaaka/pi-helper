package asr

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test binary doubles as the external ASR command and the helper that
// exercises the real managed backend across a process exit.
func TestMain(m *testing.M) {
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "fake-asr-cmd":
		os.Exit(fakeCommand(os.Args[1:]))
	case "fake-helper":
		os.Exit(fakeHelper())
	}
	// Fake binaries should exit as soon as their work is done, including under -race.
	if err := os.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func fakeCommand(args []string) int {
	mode := os.Getenv("ASR_FAKE_CMD")
	switch {
	case mode == "json":
		json.NewEncoder(os.Stdout).Encode(map[string]string{"text": strings.Join(args, " "), "language": "zh", "model": "m", "backend": "b"})
	case mode == "large-json":
		json.NewEncoder(os.Stdout).Encode(map[string]string{"text": strings.Repeat("x", 4<<20)})
	case mode == "env":
		var parts []string
		for _, k := range []string{"OMP_NUM_THREADS", "GOMAXPROCS", "PIH_TEAMS_ASR_THREADS", "LLAMA_ARG_THREADS", "EXTRA"} {
			parts = append(parts, k+"="+os.Getenv(k))
		}
		fmt.Println(strings.Join(parts, ";"))
	case mode == "sleep":
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 2
		}
		defer listener.Close()
		listener.Accept()
	case mode == "empty":
		fmt.Fprintln(os.Stderr, "no speech found")
	case strings.HasPrefix(mode, "exit:"):
		code, _ := strconv.ParseUint(strings.TrimPrefix(mode, "exit:"), 0, 32)
		fmt.Fprintln(os.Stderr, "failing on purpose")
		return int(code)
	default:
		fmt.Println(strings.Join(args, " "))
	}
	return 0
}

// ---- fake asset server ----

type assetServer struct {
	*httptest.Server
	mu      sync.Mutex
	files   map[string][]byte
	hits    map[string]int
	missing map[string]bool          // 404
	down    map[string]bool          // 503
	corrupt map[string]bool          // flip one byte
	hold    map[string]chan struct{} // send half, then wait for the channel (or the client to go away)
	stall   map[string]int           // the first N requests send half, then hang
	entered map[string]chan struct{}
	before  map[string]chan struct{}
}

func newAssetServer(t *testing.T) *assetServer {
	s := &assetServer{files: map[string][]byte{}, hits: map[string]int{}, missing: map[string]bool{}, down: map[string]bool{},
		corrupt: map[string]bool{}, hold: map[string]chan struct{}{}, stall: map[string]int{},
		entered: map[string]chan struct{}{}, before: map[string]chan struct{}{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		s.Server.CloseClientConnections() // ends held/stalled handlers
		s.Server.Close()
	})
	return s
}

func (s *assetServer) serve(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	s.mu.Lock()
	s.hits[name]++
	data, ok := s.files[name]
	missing, corrupt, hold := s.missing[name], s.corrupt[name], s.hold[name]
	entered, before := s.entered[name], s.before[name]
	stall := s.stall[name] > 0
	if stall {
		s.stall[name]--
	}
	s.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if before != nil {
		select {
		case <-before:
		case <-r.Context().Done():
			return
		}
	}
	if !ok || missing {
		http.NotFound(w, r)
		return
	}
	if s.isDown(name) {
		http.Error(w, "mirror down", http.StatusServiceUnavailable)
		return
	}
	if corrupt {
		data = append([]byte(nil), data...)
		data[len(data)/2] ^= 0xff
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if hold != nil || stall {
		w.Write(data[:len(data)/2])
		w.(http.Flusher).Flush()
		select {
		case <-hold: // nil when stalling: wait for the client to give up
		case <-r.Context().Done():
			return
		}
		w.Write(data[len(data)/2:])
		return
	}
	w.Write(data)
}

func (s *assetServer) isDown(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.down[name]
}

func (s *assetServer) hitCount(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[name]
}

func (s *assetServer) set(f func(s *assetServer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

func (s *assetServer) add(name, format string, data []byte) Asset {
	s.mu.Lock()
	s.files[name] = data
	s.mu.Unlock()
	sum := sha256.Sum256(data)
	return Asset{Name: name, URL: s.URL + "/" + name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data)), Format: format}
}

// ---- fake assets ----

var (
	selfOnce  sync.Once
	selfBytes []byte
)

func self(t *testing.T) []byte {
	selfOnce.Do(func() {
		exe, err := os.Executable()
		if err == nil {
			selfBytes, err = os.ReadFile(exe)
		}
		if err != nil {
			t.Fatal(err)
		}
	})
	return selfBytes
}

func tarGz(t *testing.T, files map[string][]byte) []byte {
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "llama-asr-test/", Typeflag: tar.TypeDir, Mode: 0o755})
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: "llama-asr-test/" + name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		tw.Write(data)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

type fixture struct {
	srv      *assetServer
	manifest Manifest
	cache    string
	log      string
	dir      string
}

// runtimeFiles is the fake runtime archive content: llama-server plus a library.
func runtimeFiles(server []byte) map[string][]byte {
	lib := "libggml-base.so"
	switch runtime.GOOS {
	case "windows":
		lib = "ggml-base.dll"
	case "darwin":
		lib = "libggml-base.dylib"
	}
	return map[string][]byte{exeName("llama-server"): server, lib: []byte("not really a library")}
}

var (
	defaultAssetsOnce             sync.Once
	defaultRuntime, defaultFFmpeg []byte
	defaultAssetsErr              error
)

func buildNativeFixture(t *testing.T) ([]byte, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), exeName("fixture"))
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", path, "./testdata/native")
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTELEMETRY=off", "CGO_ENABLED=0")
	if output, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("build ASR fixture: %w\n%s", err, output)
	}
	return os.ReadFile(path)
}

func newFixture(t *testing.T, server []byte) *fixture {
	t.Helper()
	defaultAssetsOnce.Do(func() {
		// Each fixture still installs and verifies its own archives, without
		// hashing and unpacking the race-instrumented test binary each time.
		bin, err := buildNativeFixture(t)
		if err != nil {
			defaultAssetsErr = err
			return
		}
		defaultRuntime = tarGz(t, runtimeFiles(bin))
		defaultFFmpeg = tarGz(t, map[string][]byte{exeName("ffmpeg"): bin, "LICENSE.md": []byte("LGPL")})
	})
	if defaultAssetsErr != nil {
		t.Fatal(defaultAssetsErr)
	}
	runtimeArchive := defaultRuntime
	if server != nil {
		runtimeArchive = tarGz(t, runtimeFiles(server))
	}
	f := &fixture{srv: newAssetServer(t), dir: t.TempDir()}
	f.cache = filepath.Join(f.dir, "cache")
	f.log = filepath.Join(f.dir, "fake.log")
	t.Setenv("ASR_FAKE_LOG", f.log)
	t.Setenv("ASR_FAKE_DIR", f.dir)
	t.Setenv("ASR_FAKE_SERVER", "")
	t.Setenv("ASR_FAKE_SEGMENTS", "")
	f.manifest = Manifest{
		ModelID: "test",
		Runtime: f.srv.add("llama-asr-test.tar.gz", FormatTarGz, runtimeArchive),
		Model:   f.srv.add("model.gguf", FormatFile, append([]byte("GGUF"), bytes.Repeat([]byte("m"), 4000)...)),
		MMProj:  f.srv.add("mmproj.gguf", FormatFile, append([]byte("GGUF"), bytes.Repeat([]byte("p"), 3000)...)),
		FFmpeg:  f.srv.add("ffmpeg-audio-test.tar.gz", FormatTarGz, defaultFFmpeg),
	}
	return f
}

// NewGatedSetupFixture keeps cold managed setup pending until the test releases the model download.
func NewGatedSetupFixture(t *testing.T) (*Managed, func()) {
	t.Helper()
	f := newFixture(t, nil)
	gate := make(chan struct{})
	f.srv.set(func(s *assetServer) { s.hold["model.gguf"] = gate })
	m := f.managedWithManualClock(t)
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	return m, release
}

func (f *fixture) managedWithManualClock(t *testing.T) *Managed {
	t.Helper()
	clock := newManualClock()
	return f.managed(t, func(c *ManagedConfig) {
		c.now, c.afterFunc = clock.now, clock.afterFunc
	})
}

func (f *fixture) totalBytes() int64 {
	m := f.manifest
	return m.Runtime.Size + m.Model.Size + m.MMProj.Size + m.FFmpeg.Size
}

func (f *fixture) managed(t *testing.T, mutate ...func(*ManagedConfig)) *Managed {
	t.Helper()
	mf := f.manifest
	cfg := ManagedConfig{CacheDir: f.cache, Manifest: &mf, LoadTimeout: 30 * time.Second, StallTimeout: 10 * time.Second}
	for _, fn := range mutate {
		fn(&cfg)
	}
	m := NewManaged(cfg)
	t.Cleanup(func() { m.Close() })
	return m
}

func (f *fixture) logCount(prefix string) int {
	data, _ := os.ReadFile(f.log)
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

func (f *fixture) hits() map[string]int {
	f.srv.mu.Lock()
	defer f.srv.mu.Unlock()
	out := map[string]int{}
	for k, v := range f.srv.hits {
		out[k] = v
	}
	return out
}

func (f *fixture) installDir(a Asset) string {
	pin := a.managed()
	root, _ := assetRoot(f.cache, pin)
	return filepath.Join(root, "objects", pin.ID())
}

func voiceFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// recorder collects events from Request.Notify.
type recorder struct {
	mu     sync.Mutex
	events []Event
}

func (r *recorder) notify(e Event) {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

func transcribe(t *testing.T, tr Transcriber, path string, rec *recorder, timeout time.Duration) (Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	req := Request{Path: path}
	if rec != nil {
		req.Notify = rec.notify
	}
	return tr.Transcribe(ctx, req)
}

func mustKind(t *testing.T, err error, want Kind) *Error {
	t.Helper()
	if KindOf(err) != want {
		t.Fatalf("error kind = %q, want %q (err: %v)", KindOf(err), want, err)
	}
	e, _ := err.(*Error)
	return e
}

func garbage(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	copy(b, "\x00\x01garbage") // never a valid ELF/Mach-O/PE header or a #! script
	return b
}

func tmpEntries(t *testing.T, cache string, prefixes ...string) []string {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(cache, "tmp"))
	var out []string
	for _, e := range entries {
		for _, p := range prefixes {
			if strings.HasPrefix(e.Name(), p) {
				out = append(out, e.Name())
			}
		}
	}
	return out
}
