package installtest

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const (
	releaseRoot = "/baaaaaaaka/pi-helper/releases/"
	releaseDir  = releaseRoot + "download/v1.2.3/"
	piPackage   = "@earendil-works/pi-coding-agent"
	nodeTarPath = "/dist/v22.21.1/node-v22.21.1-linux-x64.tar.xz"
)

type fixtures struct {
	url, proxy, ca string
	requests       *requestCounts
}

type requestCounts struct {
	mu     sync.Mutex
	counts map[string]int
}

func (c *requestCounts) record(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts[path]++
}

func (c *requestCounts) count(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[path]
}

func (c *requestCounts) check(t *testing.T, want map[string]int) {
	t.Helper()
	for path, n := range want {
		if got := c.count(path); got != n {
			t.Errorf("%s requested %d times, want %d", path, got, n)
		}
	}
}

func startFixtures(t *testing.T, dir string) fixtures {
	t.Helper()
	c := &requestCounts{counts: make(map[string]int)}
	static := fixtureFiles(t, dir)
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if file, ok := static[r.URL.Path]; ok {
			c.record(r.URL.Path)
			http.ServeFile(w, r, file)
			return
		}
		serveFixture(w, r, c)
	}))
	t.Cleanup(files.Close)
	proxy, ca := startConnectProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Host == "nodejs.org" && r.URL.Path == nodeTarPath:
			c.record("/node.tar.xz")
			http.ServeFile(w, r, static["/node.tar.xz"])
		case r.Host == "pi.dev" && r.URL.Path == "/api/latest-version":
			c.record(r.URL.Path)
			writeJSON(w, map[string]string{"version": "1.8.1"})
		case r.Host == "graph.microsoft.com" && r.URL.Path == "/v1.0/me":
			switch r.Header.Get("Authorization") {
			case "Bearer teams-full":
				writeJSON(w, map[string]string{"id": "fixture-id", "displayName": "Full Fixture"})
			case "Bearer teams-read":
				writeJSON(w, map[string]string{"id": "fixture-id", "displayName": "Read Fixture"})
			default:
				http.Error(w, "fixture token required", http.StatusUnauthorized)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	return fixtures{url: files.URL, proxy: proxy, ca: ca, requests: c}
}

func fixtureFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{"/node.tar.xz": filepath.Join(dir, "node.tar.xz")}
	var checksum strings.Builder
	for name, fixture := range map[string]string{"pih_1.2.3_linux_amd64": "pih", "pih_runtime_1.2.3.tar.gz": "runtime.tar.gz"} {
		path := filepath.Join(dir, fixture)
		file, err := os.Open(path)
		must(t, err)
		hash := sha256.New()
		_, err = io.Copy(hash, file)
		must(t, err)
		must(t, file.Close())
		fmt.Fprintf(&checksum, "%x  %s\n", hash.Sum(nil), name)
		files[releaseDir+name] = path
	}
	checksums := filepath.Join(t.TempDir(), "checksums.txt")
	write(t, checksums, checksum.String())
	files[releaseDir+"checksums.txt"] = checksums
	for _, v := range []string{"1.8.0", "1.8.1"} {
		files["/pi-"+v+".tgz"] = filepath.Join(dir, "earendil-works-pi-coding-agent-"+v+".tgz")
	}
	return files
}

func serveFixture(w http.ResponseWriter, r *http.Request, c *requestCounts) {
	switch r.URL.Path {
	case releaseRoot + "latest":
		http.Redirect(w, r, releaseRoot+"tag/v1.2.3", http.StatusFound)
	case releaseRoot + "tag/v1.2.3":
		w.WriteHeader(http.StatusOK)
	case "/npm/" + piPackage:
		writeJSON(w, npmManifest("http://"+r.Host))
	case "/provider.json":
		providerManifest(w, r)
	case "/v1/models", "/v1/chat/completions":
		if r.Header.Get("Authorization") != "Bearer "+testKey {
			http.Error(w, "fixture key required", http.StatusUnauthorized)
			return
		}
		c.record(r.URL.Path)
		if r.URL.Path == "/v1/models" {
			writeJSON(w, map[string]any{"object": "list", "data": []string{}})
			return
		}
		streamReply(w, r)
	default:
		http.NotFound(w, r)
	}
}

func npmManifest(base string) map[string]any {
	versions := map[string]any{}
	for _, version := range []string{"1.8.0", "1.8.1"} {
		versions[version] = map[string]any{
			"name": piPackage, "version": version, "bin": map[string]string{"pi": "dist/bundle/cli.js"},
			"dist": map[string]string{"tarball": base + "/pi-" + version + ".tgz"},
		}
	}
	return map[string]any{"name": piPackage, "dist-tags": map[string]string{"latest": "1.8.1"}, "versions": versions}
}

func streamReply(w http.ResponseWriter, r *http.Request) {
	const maxRequest = 64 << 10
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequest))
	if err != nil || !strings.Contains(string(body), `"model":"chat"`) {
		http.Error(w, "expected the fixture model", http.StatusBadRequest)
		return
	}
	text := "probe accepted"
	if strings.Contains(string(body), prompt) {
		text = answer
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, err = fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"chat\",\"choices\":[{\"index\":0,\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", text)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
}
