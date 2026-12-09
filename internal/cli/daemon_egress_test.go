package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/semver"
)

func TestDaemonAppliesEgressPreloadOnlyToPiHost(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node 22 is required for the subprocess fixture")
	}
	version, err := exec.CommandContext(t.Context(), node, "--version").Output()
	if err != nil || semver.Compare(strings.TrimSpace(string(version)), "v22.19.0") < 0 {
		t.Skip("Node 22.19 or later is required for the subprocess fixture")
	}
	root := t.TempDir()
	host := filepath.Join(root, "pih-host", "src", "main.ts")
	other := filepath.Join(root, "teams.mjs")
	preload := filepath.Join(root, "pih-control", "src", "egress-preload.ts")
	writePiLaunchFixture(t, host, `if (!globalThis.checkedOrigin) throw Error("missing origin check");`, 0o600)
	writePiLaunchFixture(t, other, `if (globalThis.checkedOrigin) throw Error("unexpected Pi preloader");`, 0o600)
	writePiLaunchFixture(t, preload, `globalThis.checkedOrigin = process.env.PIH_CONNECT_PROXY === "http://127.0.0.1:1";`, 0o600)
	t.Setenv("NODE_OPTIONS", "")
	r := cliRuntime{proxyURL: "http://127.0.0.1:1", configPath: filepath.Join(root, "config.sqlite")}
	env, err := r.daemonHostEnv(t.Context(), host, r.proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{host, other} {
		child := exec.CommandContext(t.Context(), node, entry)
		child.Env = append(os.Environ(), env...)
		if output, err := child.CombinedOutput(); err != nil {
			t.Fatalf("run %s: %v\n%s", filepath.Base(entry), err, output)
		}
	}
}
