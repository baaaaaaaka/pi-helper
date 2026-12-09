package math

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/update/pi"
)

const cjkFormula = "\x5ctext{中文}"

func TestManagedNodeAndOnDemandFont(t *testing.T) {
	font := testFont('中', '文')
	release := make(chan struct{})
	f := newFixture(t, font, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
			_, _ = w.Write(font)
		case <-r.Context().Done():
		}
	})
	assertFormula(t, f.adapter, "x^2", texOnly)
	waitAcquisition(t, &f.renderer.node)
	assertFormula(t, f.adapter, "x^2", withImage)
	if f.fontHits.Load() != 0 {
		t.Fatal("font fetched for a formula without external text")
	}

	assertFormula(t, f.adapter, cjkFormula, texOnly)
	close(release)
	waitAcquisition(t, f.font())
	assertFormula(t, f.adapter, cjkFormula, withImage)
	if f.fontHits.Load() != 1 || f.nodeHits.Load() != 1 {
		t.Fatalf("requests: font %d, Node %d", f.fontHits.Load(), f.nodeHits.Load())
	}

	if err := f.manager.Collect(nil); err != nil {
		t.Fatal(err)
	}
	nodePath, fontPath := f.renderer.node.value.runtime.Node, f.font().value.Path
	assertPayload(t, nodePath, true)
	assertPayload(t, fontPath, true)
	if err := f.renderer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Collect(nil); err != nil {
		t.Fatal(err)
	}
	assertPayload(t, nodePath, false)
	assertPayload(t, fontPath, false)
}

func TestFontFailuresFallBack(t *testing.T) {
	t.Run("missing glyph", func(t *testing.T) {
		f := newFixture(t, testFont('中'), nil)
		startFont(t, f)
		assertFormula(t, f.adapter, cjkFormula, texOnly)
		if f.fontHits.Load() != 1 {
			t.Fatalf("requests: %d", f.fontHits.Load())
		}
	})
	t.Run("HTTP failure", func(t *testing.T) {
		f := newFixture(t, testFont('中', '文'), func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		})
		startFont(t, f)
		assertFormula(t, f.adapter, cjkFormula, texOnly)
		if err := f.font().err; assets.KindOf(err) != assets.Network {
			t.Fatalf("font acquisition: %v", err)
		}
	})
	t.Run("unsupported text", func(t *testing.T) {
		f := newFixture(t, testFont('中'), nil)
		assertFormula(t, f.adapter, "x^2", texOnly)
		waitAcquisition(t, &f.renderer.node)
		assertFormula(t, f.adapter, "\x5ctext{한}", texOnly)
		if f.fontHits.Load() != 0 {
			t.Fatal("font fetched although its range does not match")
		}
	})
}

func TestStalledFontDoesNotHoldAnswer(t *testing.T) {
	requested := make(chan struct{})
	f := newFixture(t, testFont('中', '文'), func(_ http.ResponseWriter, r *http.Request) {
		close(requested)
		<-r.Context().Done()
	})
	assertFormula(t, f.adapter, "x^2", texOnly)
	waitAcquisition(t, &f.renderer.node)
	assertFormula(t, f.adapter, cjkFormula, texOnly)
	<-requested
	assertFormula(t, f.adapter, cjkFormula, texOnly)
	assertFormula(t, f.adapter, "x^2", withImage)
	if f.fontHits.Load() != 1 {
		t.Fatalf("concurrent acquisition requests: %d", f.fontHits.Load())
	}
	if err := f.renderer.Close(); err != nil {
		t.Fatal(err)
	}
}

func startFont(t *testing.T, f *fixture) {
	t.Helper()
	assertFormula(t, f.adapter, "x^2", texOnly)
	waitAcquisition(t, &f.renderer.node)
	assertFormula(t, f.adapter, cjkFormula, texOnly)
	waitAcquisition(t, f.font())
}

type formulaOutput uint8

const (
	texOnly formulaOutput = iota
	withImage
)

func assertFormula(t *testing.T, a *teams.Adapter, source string, want formulaOutput) {
	t.Helper()
	doc := channel.RichDoc{Label: "Pi answer", Markdown: "<m>\n" + source + "\n</m>\n\nAnswer continues.", Math: true}
	parts, err := a.Render(t.Context(), doc)
	if err != nil || len(parts) != 1 {
		t.Fatalf("render: %d parts, %v", len(parts), err)
	}
	var message struct {
		Body           struct{ Content string }
		HostedContents []json.RawMessage
	}
	if err := json.Unmarshal([]byte(parts[0].Body), &message); err != nil {
		t.Fatal(err)
	}
	body := message.Body.Content
	if !strings.Contains(body, "<pre><code>\n"+source+"\n</code></pre>") ||
		!strings.Contains(body, "Answer continues.") || strings.Contains(body, "<img") != (want == withImage) ||
		(len(message.HostedContents) == 1) != (want == withImage) {
		t.Fatalf("unexpected HTML (image=%v): %s", want == withImage, body)
	}
}

type fixture struct {
	renderer *Renderer
	adapter  *teams.Adapter
	manager  *assets.Manager
	nodeHits atomic.Int32
	fontHits atomic.Int32
}

func (f *fixture) font() *acquisition[*assets.Reference] {
	for _, font := range f.renderer.fonts.entries {
		return &font.download
	}
	panic("missing test font")
}

func newFixture(t *testing.T, font []byte, fontHandler http.HandlerFunc) *fixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the Node stand-in is a shell script")
	}
	f := &fixture{}
	node := nodeArchive(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node":
			f.nodeHits.Add(1)
			_, _ = w.Write(node)
		case "/font":
			f.fontHits.Add(1)
			if fontHandler == nil {
				_, _ = w.Write(font)
			} else {
				fontHandler(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	proxy, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	// A direct request to either fixture hostname cannot reach the HTTP server.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyURL(proxy)
	t.Cleanup(transport.CloseIdleConnections)
	f.manager = assets.New(filepath.Join(dir, "assets"), &http.Client{Transport: transport})
	cache := rendererCache(t, dir)
	nodePin := assets.Asset{
		URL: "http://node-assets.invalid/node", SHA256: fmt.Sprintf("%x", sha256.Sum256(node)),
		Size: int64(len(node)), Format: assets.FormatTarGz,
	}
	r, err := New(Config{
		Assets: f.manager, Dir: cache, Node: pi.NodeResolver{
			SystemNode: filepath.Join(dir, "missing-system-node"), PrivatePin: &nodePin,
		},
		Fonts: []teams.FontAsset{{
			ID: "test-cjk", Version: "1", Filename: "TestCJK.ttf", Family: "Test CJK",
			URL: "http://font-assets.invalid/font", SHA256: fmt.Sprintf("%x", sha256.Sum256(font)),
			Size: int64(len(font)), Matches: teams.DefaultMathFonts[0].Matches,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	f.renderer = r
	f.adapter, err = teams.New(teams.Config{Tokens: testTokens{}, Math: r})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

type testTokens struct{}

func (testTokens) Token(context.Context) (string, error) {
	return "", fmt.Errorf("unexpected Graph request")
}
func (testTokens) Refresh(context.Context, string) (string, error) {
	return "", fmt.Errorf("unexpected Graph request")
}

func waitAcquisition[T interface{ Close() error }](t *testing.T, a *acquisition[T]) {
	t.Helper()
	a.mu.Lock()
	done := a.done
	a.mu.Unlock()
	if done == nil {
		t.Fatal("acquisition did not start")
	}
	<-done
}

func assertPayload(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if want && err != nil || !want && !os.IsNotExist(err) {
		t.Fatalf("asset %s: existence wanted=%v, stat=%v", path, want, err)
	}
}

func rendererCache(t *testing.T, dir string) string {
	t.Helper()
	cache := filepath.Join(dir, "math")
	root := filepath.Join(cache, "mathjax-4.1.2_resvg-js-2.6.2_ch1")
	script, err := os.ReadFile("../channel/teams/mathjs/renderer.mjs")
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{
		"renderer.mjs":                              script,
		"node_modules/mathjax/package.json":         []byte("{}"),
		"node_modules/@resvg/resvg-js/package.json": []byte("{}"),
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return cache
}

func nodeArchive(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	tarFile := tar.NewWriter(gz)
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = --version ]; then printf 'v22.21.1\\n'; exit; fi\n" +
		"input=$(cat)\n" +
		"case \"$input\" in *中文*) text=中文;; *한*) text=한;; *) text=;; esac\n" +
		"printf '{\"results\":[{\"index\":0,\"png\":\"" + pngFixture(t) +
		"\",\"width\":1,\"height\":1,\"text\":\"%s\"}]}' \"$text\"\n"
	for name, body := range map[string]string{
		"node/bin/node": script,
		"node/lib/node_modules/npm/bin/npm-cli.js": "",
	} {
		if err := tarFile.WriteHeader(&tar.Header{Name: name, Size: int64(len(body)), Mode: 0700}); err != nil {
			t.Fatal(err)
		}
		if _, err := tarFile.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarFile.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func pngFixture(t *testing.T) string {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(data.Bytes())
}

// testFont builds a minimal SFNT with a format 12 Unicode cmap covering runes.
func testFont(runes ...rune) []byte {
	sort.Slice(runes, func(i, j int) bool { return runes[i] < runes[j] })
	var sub bytes.Buffer
	w := func(v any) { _ = binary.Write(&sub, binary.BigEndian, v) }
	w(uint16(12))
	w(uint16(0))
	w(uint32(16 + 12*len(runes)))
	w(uint32(0))
	w(uint32(len(runes)))
	for i, r := range runes {
		w(uint32(r))
		w(uint32(r))
		w(uint32(i + 1))
	}
	var cmap bytes.Buffer
	_ = binary.Write(&cmap, binary.BigEndian, []uint16{0, 1, 3, 10})
	_ = binary.Write(&cmap, binary.BigEndian, uint32(12))
	cmap.Write(sub.Bytes())
	var font bytes.Buffer
	_ = binary.Write(&font, binary.BigEndian, []uint32{0x00010000})
	_ = binary.Write(&font, binary.BigEndian, []uint16{1, 16, 0, 0})
	font.WriteString("cmap")
	_ = binary.Write(&font, binary.BigEndian, []uint32{0, 12 + 16, uint32(cmap.Len())})
	font.Write(cmap.Bytes())
	return font.Bytes()
}
