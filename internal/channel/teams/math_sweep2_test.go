package teams

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const stubMathJax = `export default {
  init() {}, done() {}, tex2svgPromise() {},
  startup: {adaptor: {
    tags: (_, tag) => tag === "svg" ? [{}] : [],
    getAttribute: (_, name) => name === "viewBox" ? "0 0 10 10" : "10px",
    setAttribute() {}, serializeXML: () => "<svg/>",
  }},
};`

const stubResvg = `export class Resvg {
  constructor() { this.width = 4; this.height = 4; }
  render() { return {width: 4, height: 4, asPng: () => Buffer.from("png")}; }
}`

func TestMathRejectsDimensionsBeforeRasterization(t *testing.T) {
	dir := t.TempDir()
	fixtureMathRuntime(t, dir, `export class Resvg {
  constructor() { this.width = 60000; this.height = 60000; }
  render() { throw new Error("rasterizer must not run"); }
}`)
	m := &NodeMath{Node: managedTestNode(t), root: dir, Fonts: []FontAsset{}}
	result, err := m.Render(t.Context(), []string{"x"})
	if err != nil || len(result) != 1 || result[0].Err == nil ||
		!strings.Contains(result[0].Err.Error(), "invalid_dimensions") {
		t.Fatalf("oversize formula: %+v, %v", result, err)
	}
}

func TestMathRepairsBrokenNativeDependency(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake npm is a shell script")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, mathRuntimeName)
	fixtureMathRuntime(t, root, `import "./absent.node"; export class Resvg {}`)
	replacement := filepath.Join(dir, "modules")
	fixtureMathRuntime(t, replacement, stubResvg)
	npm := filepath.Join(dir, "npm")
	writeScript(t, npm, "cp -R '"+filepath.Join(replacement, "node_modules")+"' .\n")
	m := &NodeMath{Dir: dir, Node: managedTestNode(t), Npm: npm, Fonts: []FontAsset{}}
	if _, err := m.Render(t.Context(), []string{"x"}); err == nil {
		t.Fatal("broken resvg should fail the first render")
	}
	if err := m.PrepareRuntime(t.Context()); err != nil {
		t.Fatal(err)
	}
	result, err := m.Render(t.Context(), []string{"x"})
	if err != nil || len(result) != 1 || result[0].Err != nil || string(result[0].PNG) != "png" {
		t.Fatalf("repaired renderer: %+v, %v", result, err)
	}
}

func fixtureMathRuntime(t *testing.T, dir, resvg string) {
	t.Helper()
	renderer, err := mathjsFiles.ReadFile("mathjs/renderer.mjs")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"renderer.mjs":                              string(renderer),
		"node_modules/mathjax/package.json":         "{}",
		"node_modules/mathjax/node-main.mjs":        stubMathJax,
		"node_modules/@resvg/resvg-js/package.json": `{"type":"module","main":"index.js"}`,
		"node_modules/@resvg/resvg-js/index.js":     resvg,
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
