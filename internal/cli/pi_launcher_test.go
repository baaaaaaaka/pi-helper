package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/node/pih-control"
)

func TestPiLaunchPreservesNativeArgumentsAndExitCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture Node is a POSIX script")
	}
	root := t.TempDir()
	control := filepath.Join(root, "node", "pih-control", "src")
	launcher := filepath.Join(root, "node", "pi-launcher", "src", "main.ts")
	entry := preparePiLaunchFixture(t, root, "1.8.1")
	config := filepath.Join(root, "config.sqlite")
	agent := filepath.Join(root, "pi agent")
	bin := filepath.Join(root, "bin")
	writePiLaunchFixture(t, launcher, "", 0o600)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PIH_PI_ENTRY", filepath.Join(root, "external", "index.js"))
	t.Setenv("PIH_EGRESS_DIR", control)
	t.Setenv("PIH_CONFIG", config)
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	args := []string{"--agent-dir", "other agent", "auth", "--help", "--", "with spaces", ""}
	want := strings.Join(append([]string{entry, config, agent, nodecache.PiGCFlag, launcher}, args...), "\n") + "\n"
	for status, expected := range map[string]int{"0": 0, "37": 37, "255": 255, "SIGTERM": 143} {
		t.Run(status, func(t *testing.T) {
			t.Setenv("PIH_TEST_NODE_EXIT", status)
			var out, stderr bytes.Buffer
			code := Execute(t.Context(), append([]string{"pi-launch"}, args...), strings.NewReader(""), &out, &stderr)
			if code != expected || out.String() != want {
				t.Fatalf("exit %d, stdout %q, stderr %q; want exit %d and stdout %q", code, &out, &stderr, expected, want)
			}
		})
	}
}

func preparePiLaunchFixture(t *testing.T, root, version string) string {
	t.Helper()
	dist := filepath.Join(root, "pi", "versions", version, "node_modules", filepath.FromSlash(piModule), "dist")
	writePiLaunchFixture(t, filepath.Join(root, "pi", "current"), version+"\n", 0o600)
	writePiLaunchFixture(t, filepath.Join(dist, "bundle", "cli.js"), "", 0o600)
	writePiLaunchFixture(t, filepath.Join(dist, "index.js"), "", 0o600)
	node := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo v22.21.1; exit 0; fi\n" +
		"printf '%s\\n' \"$PIH_PI_ENTRY\" \"$PIH_CONFIG\" \"$PI_CODING_AGENT_DIR\" \"$@\"\n" +
		"if [ \"$PIH_TEST_NODE_EXIT\" = SIGTERM ]; then kill -TERM \"$$\"; fi\nexit \"$PIH_TEST_NODE_EXIT\"\n"
	writePiLaunchFixture(t, filepath.Join(root, "bin", "node"), node, 0o700)
	writePiLaunchFixture(t, filepath.Join(root, "bin", "npm"), "#!/bin/sh\nexit 1\n", 0o700)
	return filepath.Join(dist, "index.js")
}

func writePiLaunchFixture(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func TestDaemonFindsHostInInstalledRuntime(t *testing.T) {
	root := t.TempDir()
	control := filepath.Join(root, "node", "pih-control", "src")
	host := filepath.Join(root, "node", "pih-host", "src", "main.ts")
	writePiLaunchFixture(t, host, "", 0o600)
	t.Setenv("PIH_HOST_ENTRY", "")
	t.Setenv("PIH_EGRESS_DIR", control)
	if got, err := daemonHostEntry(); err != nil || got != host {
		t.Fatalf("daemon host = %q, %v; want %q", got, err, host)
	}
}

func TestRunPiUsesManagedLauncher(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture Node is a POSIX script")
	}
	root := t.TempDir()
	entry := preparePiLaunchFixture(t, root, "1.8.1")
	control := filepath.Join(root, "node", "pih-control", "src")
	launcher := filepath.Join(root, "node", "pi-launcher", "src", "main.ts")
	writePiLaunchFixture(t, launcher, "", 0o600)
	t.Setenv("PATH", filepath.Join(root, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PIH_PI_ENTRY", "")
	t.Setenv("PIH_EGRESS_DIR", control)
	t.Setenv("PIH_CONFIG", filepath.Join(root, "config.sqlite"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(root, "agent"))
	t.Setenv("PIH_TEST_NODE_EXIT", "37")

	var out, stderr bytes.Buffer
	args := []string{"run", "--", "pi", "--session", "history.jsonl"}
	code := Execute(t.Context(), args, strings.NewReader(""), &out, &stderr)
	want := entry + "\n"
	if code != 37 || !strings.HasPrefix(out.String(), want) ||
		!strings.HasSuffix(out.String(), launcher+"\n--session\nhistory.jsonl\n") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
	}
}
