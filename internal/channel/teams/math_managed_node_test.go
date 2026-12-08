package teams

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func managedTestNode(t *testing.T) string {
	t.Helper()
	if node := os.Getenv("PIH_TEST_NODE"); node != "" {
		return node
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	bin := "node"
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	return filepath.Join(home, ".local", "share", "pih-dev", "node", "bin", bin)
}

func TestNodeMathUsesManagedExecutable(t *testing.T) {
	dir := t.TempDir()
	renderer := []byte(`let input = "";
for await (const chunk of process.stdin) input += chunk;
const {items} = JSON.parse(input);
const results = items.map(({index, source}) => ({index, png: "AQID", width: source.length, height: 1}));
process.stdout.write(JSON.stringify({results}));`)
	if err := os.WriteFile(filepath.Join(dir, "renderer.mjs"), renderer, 0600); err != nil {
		t.Fatal(err)
	}
	m := &NodeMath{Node: managedTestNode(t), root: dir, Fonts: []FontAsset{}}
	res, err := m.Render(context.Background(), []string{"x", "y^2"})
	if err != nil || len(res) != 2 || res[0].Width != 1 || res[1].Width != 3 {
		t.Fatalf("managed Node results: %+v, %v", res, err)
	}
}

func TestNodeMathRealRenderer(t *testing.T) {
	modules := os.Getenv("PIH_TEST_MATH_MODULES")
	if modules == "" {
		t.Skip("set PIH_TEST_MATH_MODULES to a local installation of the pinned node_modules")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, mathRuntimeName)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	renderer, err := mathjsFiles.ReadFile("mathjs/renderer.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "renderer.mjs"), renderer, 0600); err != nil {
		t.Fatal(err)
	}
	modules, err = filepath.Abs(modules)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(modules, filepath.Join(root, "node_modules")); err != nil {
		t.Fatal(err)
	}
	if !mathRuntimeReady(root) {
		t.Fatal("pinned math runtime is incomplete")
	}
	m := &NodeMath{Dir: dir, Node: managedTestNode(t), Fonts: []FontAsset{}}
	res, err := m.Render(context.Background(), []string{`\frac{a}{b}`, `\pihUnknownMacro`})
	if err != nil || len(res) != 2 || res[0].Err != nil || res[0].Width <= 0 || res[0].Height <= 0 || len(res[0].PNG) < 8 || res[1].Err == nil {
		t.Fatalf("real renderer: %+v, %v", res, err)
	}
}
