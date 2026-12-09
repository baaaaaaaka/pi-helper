package cli

import (
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/spf13/cobra"
)

func TestFetchLocalProviderPackage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider #1.json")
	writePiLaunchFixture(t, path, "manifest", 0o600)
	slash := filepath.ToSlash(path)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	r := cliRuntime{}
	for _, source := range []string{path, (&url.URL{Scheme: "file", Path: slash}).String()} {
		data, err := r.fetchPackage(t.Context(), source)
		if err != nil || string(data) != "manifest" {
			t.Fatalf("%q: contents = %q, error = %v", source, data, err)
		}
	}
	if _, err := r.fetchPackage(t.Context(), "file://remote.example/path.json"); err == nil {
		t.Fatal("accepted a nonlocal file URL")
	}
	if _, err := r.fetchPackage(t.Context(), filepath.Dir(path)); err == nil {
		t.Fatal("accepted a directory as a manifest")
	}
}

func TestColdPiOpenRetriesSettingsBeforeActivatingPi(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture Node is a POSIX script")
	}
	root := t.TempDir()
	preparePiLaunchFixture(t, root, piPin)
	current := filepath.Join(root, "pi", "current")
	if err := os.Remove(current); err != nil {
		t.Fatal(err)
	}
	writePiLaunchFixture(t, filepath.Join(root, "pi", "versions", piPin, ".ready"), "", 0o600)
	t.Setenv("PATH", filepath.Join(root, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := cliRuntime{configPath: filepath.Join(root, "config.sqlite"), agentDir: filepath.Join(root, "agent")}
	lock := filepath.Join(r.agentDir, "settings.json.lock")
	if err := os.MkdirAll(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := r.openManagedPi(t.Context()); !errors.Is(err, os.ErrExist) {
		t.Fatalf("open with locked settings: %v", err)
	}
	if _, err := os.Stat(current); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Pi activated before settings were ready: %v", err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	closePi, err := r.openManagedPi(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := closePi(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(r.agentDir, "settings.json"))
	if err != nil || !strings.Contains(string(data), "selfUpdateCommand") {
		t.Fatalf("self-update settings: %q, %v", data, err)
	}
}

func TestSavePiDefaultsSetsExitStatusAfterFlush(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires CI Node 22")
	}
	version, err := exec.Command(node, "--version").Output()
	if err != nil || !strings.HasPrefix(string(version), "v22.") {
		t.Skip("requires CI Node 22")
	}
	t.Setenv("NODE_OPTIONS", "")
	t.Setenv("NODE_COMPILE_CACHE", "")
	t.Setenv("NODE_DISABLE_COMPILE_CACHE", "1")
	dir := t.TempDir()
	entry := filepath.Join(dir, "pi.mjs")
	const fake = `
import { writeFile } from "node:fs/promises";
process.once("exit", () => { process.exitCode ??= -1; });
const settings = {};
export class ProjectTrustStore { get() { return true; } }
export class SettingsManager {
    static create() { return new SettingsManager(); }
    drainErrors() { return []; }
    getGlobalSettings() { return settings; }
    setDefaultThinkingLevel(level) { settings.level = level; }
    setDefaultModelAndProvider(provider, model) { Object.assign(settings, { provider, model }); }
    flush() { return writeFile(new URL("saved.json", import.meta.url), JSON.stringify(settings)); }
}
`
	writePiLaunchFixture(t, entry, fake, 0o600)
	r := cliRuntime{node: node, entry: entry, agentDir: dir, configPath: filepath.Join(dir, "config.sqlite")}
	err = r.saveDefault(t.Context(), setup.Model{Provider: "fixture", ID: "chat"}, "high")
	got, readErr := os.ReadFile(filepath.Join(dir, "saved.json"))
	if err != nil || readErr != nil || string(got) != `{"level":"high","provider":"fixture","model":"chat"}` {
		t.Fatalf("saved = %s, save error = %v, read error = %v", got, err, readErr)
	}
}

func TestManagedUpgradeLeavesCurrentWhenSettingsAreLocked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture Node is a POSIX script")
	}
	root := t.TempDir()
	preparePiLaunchFixture(t, root, "1.8.1")
	ready := filepath.Join(root, "pi", "versions", "1.8.1", ".ready")
	writePiLaunchFixture(t, ready, "", 0o600)
	preparePiLaunchFixture(t, root, "1.8.2")
	writePiLaunchFixture(t, filepath.Join(root, "pi", "versions", "1.8.2", ".ready"), "", 0o600)
	current := filepath.Join(root, "pi", "current")
	writePiLaunchFixture(t, current, "1.8.1\n", 0o600)
	t.Setenv("PATH", filepath.Join(root, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := cliRuntime{configPath: filepath.Join(root, "config.sqlite"), agentDir: filepath.Join(root, "agent")}
	if err := os.MkdirAll(filepath.Join(r.agentDir, "settings.json.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := r.upgradeManagedPi(t.Context(), "1.8.2"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("upgrade with locked settings: %v", err)
	}
	data, err := os.ReadFile(current)
	if err != nil || string(data) != "1.8.1\n" {
		t.Fatalf("active version after failed upgrade = %q, %v", data, err)
	}
}

func TestSetupDoesNotSaveRejectedAPIKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture Node is a POSIX script")
	}
	dir := t.TempDir()
	node := filepath.Join(dir, "node")
	writePiLaunchFixture(t, node, `#!/bin/sh
for arg in "$@"; do
    case "$arg" in
    login) printf '%s' '{"fixture":{"type":"api_key","key":"staged"}}' > "$PI_CODING_AGENT_DIR/auth.json"; exit;;
    probe-key) test "$PIH_TEST_KEY_VALID" = yes; exit;;
    esac
done
exit 0
`, 0o700)
	agent := filepath.Join(dir, "agent")
	auth := filepath.Join(agent, "auth.json")
	const before = `{"other":{"type":"api_key","key":"keep"}}`
	writePiLaunchFixture(t, auth, before, 0o600)
	r := cliRuntime{node: node, cli: "cli.js", configPath: filepath.Join(dir, "config.sqlite"), agentDir: agent}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetOut(io.Discard)
	p := setup.LoginProvider{ID: "fixture", APIKey: true}
	t.Setenv("PIH_TEST_KEY_VALID", "no")
	if err := r.login(cmd, p); err == nil {
		t.Fatal("accepted the rejected key")
	}
	if got, err := os.ReadFile(auth); err != nil || string(got) != before {
		t.Fatalf("failed login changed existing credentials: %s, %v", got, err)
	}
	t.Setenv("PIH_TEST_KEY_VALID", "yes")
	if err := r.login(cmd, p); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(auth)
	if err != nil || !strings.Contains(string(got), `"key": "staged"`) || !strings.Contains(string(got), `"key": "keep"`) {
		t.Fatalf("validated credential was not merged: %s, %v", got, err)
	}
}
