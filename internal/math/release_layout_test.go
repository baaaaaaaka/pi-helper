//go:build !windows

package math

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/update/pi"
)

func TestReleaseLayoutWarmsMathWithoutSystemNPM(t *testing.T) {
	dir := t.TempDir()
	const release = "95cf2185eccdd016113d3e29513c0ab24a26e1283f684072846cf70e6e3dae16"
	bin := filepath.Join(dir, "bin")
	control := filepath.Join(bin, ".pih-runtime", release, "node", "pih-control", "src")
	if err := os.MkdirAll(control, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, ".pih-runtime", "current"), []byte(release+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PIH_EGRESS_DIR", control)
	t.Setenv("PATH", bin)
	node, npm := releaseMathNode(t, dir)
	r, err := New(Config{
		Dir: filepath.Join(dir, "cache", "pih", "math"), Assets: assets.New(filepath.Join(dir, "config", "pih", "assets"), nil),
		Node: pi.NodeResolver{SystemNode: node, SystemNPM: npm},
		Env:  []string{"https_proxy=http://fixture.invalid:3128"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	r.Warm()
	waitAcquisition(t, &r.node)
	a, err := teams.New(teams.Config{Tokens: testTokens{}, Math: r})
	if err != nil {
		t.Fatal(err)
	}
	assertFormula(t, a, `x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`, withImage)
}

func TestReleaseMathInstallFailureReportsFallback(t *testing.T) {
	dir := t.TempDir()
	node, npm := releaseMathNode(t, dir)
	var reported []string
	r, err := New(Config{
		Dir: filepath.Join(dir, "cache", "math"), Assets: assets.New(filepath.Join(dir, "assets"), nil),
		Node:       pi.NodeResolver{SystemNode: node, SystemNPM: npm},
		Env:        []string{"https_proxy="},
		LogFailure: func(category string) { reported = append(reported, category) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.Warm()
	waitAcquisition(t, &r.node)
	a, err := teams.New(teams.Config{Tokens: testTokens{}, Math: r})
	if err != nil {
		t.Fatal(err)
	}
	assertFormula(t, a, "x^2", texOnly)
	assertFormula(t, a, "x^2", texOnly)
	if len(reported) != 1 || reported[0] != "Teams math dependency installation" {
		t.Fatalf("unexpected fallback diagnostics: %v", reported)
	}
}

func releaseMathNode(t *testing.T, dir string) (string, string) {
	t.Helper()
	private := filepath.Join(dir, "config", "pih", "assets", "objects", "fixture-tar.xz", "files")
	node := filepath.Join(private, "node")
	npm := filepath.Join(private, "node_modules", "npm", "bin", "npm-cli.js")
	if err := os.MkdirAll(filepath.Dir(npm), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(npm, nil, 0600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
set -eu
case "$1" in
--version) printf 'v22.21.1\n' ;;
*/npm-cli.js)
    test "$2" = ci && test "$https_proxy" = http://fixture.invalid:3128
    test -f package-lock.json && test -f renderer.mjs
    /bin/mkdir -p node_modules/mathjax node_modules/@resvg/resvg-js
    printf '{}' > node_modules/mathjax/package.json
    printf '{}' > node_modules/@resvg/resvg-js/package.json ;;
*/renderer.mjs)
    if [ "${2-}" = --check-runtime ]; then
        test -f node_modules/mathjax/package.json
        test -f node_modules/@resvg/resvg-js/package.json
        exit 0
    fi
    formula=$(/bin/cat)
    case "$formula" in *sqrt*) ;; *) exit 4 ;; esac
    printf '%s' 'RESULT' ;;
*) exit 5 ;;
esac
`
	png := `{"results":[{"index":0,"png":"` + pngFixture(t) + `","width":1,"height":1}]}`
	if err := os.WriteFile(node, []byte(strings.Replace(script, "RESULT", png, 1)), 0700); err != nil {
		t.Fatal(err)
	}
	return node, npm
}
