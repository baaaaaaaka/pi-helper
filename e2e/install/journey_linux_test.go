package installtest

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/provider"
)

const (
	prompt  = "L3 clean install conversation"
	answer  = "L3 fixture reply"
	testKey = "l3-fixture-secret"
)

type journey struct {
	assets, home, bin, root, script string
	env                             []string
}

func TestCleanInstall(t *testing.T) {
	assets := os.Getenv("PIH_INSTALL_TEST_FIXTURES")
	if assets == "" {
		t.Skip("run e2e/install/container.sh in an offline disposable container")
	}
	assertOffline(t)
	services := startFixtures(t, assets)
	j := newJourney(t, assets, services)
	j.install(t, services)
	j.checkTeamsAuth(t)
	t.Log("Verified private Node, managed Pi, proxy selection, provider key and defaults")
	j.checkConversation(t, services)
	t.Log("Verified the managed Node, M10 launcher and conversation discovery by pih history list")
	j.checkUpgradeAndReinstall(t, services)
	t.Log("Verified native pi update and idempotent reinstallation")
	j.checkHistory(t)
}

func assertOffline(t *testing.T) {
	t.Helper()
	ifaces, err := net.Interfaces()
	must(t, err)
	if len(ifaces) != 1 || ifaces[0].Flags&net.FlagLoopback == 0 {
		t.Fatal("installation test requires a disposable container with only a loopback interface")
	}
	for _, name := range []string{"node", "pi", "pih"} {
		if path, err := exec.LookPath(name); err == nil {
			t.Fatalf("the installation container already provides %s at %s", name, path)
		}
	}
}

func newJourney(t *testing.T, assets string, s fixtures) journey {
	t.Helper()
	home := t.TempDir()
	tools := filepath.Join(home, "tools")
	j := journey{home: home, assets: assets, bin: filepath.Join(home, "install bin"),
		root: filepath.Join(home, "config", "pih")}
	script, err := filepath.Abs("../../install.sh")
	must(t, err)
	j.script = script
	must(t, os.Mkdir(tools, 0o700))
	self, err := os.Executable()
	must(t, err)
	must(t, os.Symlink(self, filepath.Join(tools, "ssh")))
	j.env = []string{
		"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Dir(j.root), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
		"TMPDIR=" + home, "TERM=xterm-256color", "SHELL=/bin/sh", "PATH=" + tools + ":/usr/bin:/bin",
		"PIH_INSTALL_DIR=" + j.bin, "PIH_RELEASE_BASE=" + s.url, "PIH_API_BASE=" + s.url,
		"NPM_CONFIG_REGISTRY=" + s.url + "/npm/", "NPM_CONFIG_UPDATE_NOTIFIER=false",
		"SSL_CERT_FILE=" + s.ca, "NODE_EXTRA_CA_CERTS=" + s.ca, "INSTALL_TEST_CONNECT=" + s.proxy,
	}
	return j
}

func (j journey) install(t *testing.T, s fixtures) {
	t.Helper()
	run := j.terminal(t, "/bin/sh", "-c", `cat "$1" | sh -s --`, "sh", j.script)
	run.expect("Use SSH proxy for Pi? (y/n) [n]: ", "y\n")
	if got := s.requests.count("/node.tar.xz"); got != 0 {
		t.Fatalf("Node download started before proxy selection, requests: %d", got)
	}
	_, port, err := net.SplitHostPort(s.proxy)
	must(t, err)
	run.expect("SSH host (required): ", "127.0.0.1\n")
	run.expect("SSH port [22]: ", port+"\n")
	run.expect("SSH user (required): ", "fixture\n")
	run.expect("Choose how to configure Pi credentials [1]: ", "2\n")
	run.expect("Provider package address: ", s.url+"/provider.json\n")
	run.expect("Approve these addresses? (y/n) [n]: ", "y\n")
	run.expect("API key: ", testKey+"\n")
	run.expect("Choose a default model [1]: ", "1\n")
	run.expect("Choose a reasoning effort [off]: ", "\n")
	transcript := run.finish()
	contains(t, transcript, "Installed provider fixture")
	excludes(t, transcript, testKey, "Apply recommended configuration")
	settings := read(t, j.agent("settings.json"))
	contains(t, settings, `"defaultProvider": "fixture"`, `"defaultModel": "chat"`, `"defaultThinkingLevel": "off"`)
	contains(t, read(t, j.agent("models.json")), "!pih secret get fixture-key")
	excludes(t, read(t, j.agent("models.json")), testKey)
	j.assertCurrent(t, "1.8.0")
	s.requests.check(t, map[string]int{"/node.tar.xz": 1, "/pi-1.8.0.tgz": 1, "/v1/models": 1, "/v1/chat/completions": 1})
}

func (j journey) checkTeamsAuth(t *testing.T) {
	t.Helper()
	const expiresIn2100 = 4102444800
	db := filepath.Join(j.home, "test-teams-tokens.sqlite")
	for _, slot := range []string{"read", "full"} {
		must(t, teams.WriteTokenCache(teams.TokenLocation{Database: db, Slot: slot}, teams.TokenCache{
			AccessToken: "teams-" + slot, RefreshToken: "unused", ExpiresAt: expiresIn2100,
		}))
	}
	j.env = append(slices.Clone(j.env),
		"PIH_TEAMS_TENANT_ID=fixture-tenant", "PIH_TEAMS_CLIENT_ID=fixture-full", "PIH_TEAMS_READ_CLIENT_ID=fixture-read",
		"PIH_TEAMS_FULL_TOKEN_CACHE="+db, "PIH_TEAMS_READ_TOKEN_CACHE="+db, "INSTALL_TEST_SSH_EXIT_255=1")
	contains(t, j.activated(t, "pih", "teams", "auth"), "Authenticated as Full Fixture")
	contains(t, j.activated(t, "pih", "teams", "auth", "read"), "Authenticated read access as Read Fixture")
	contains(t, j.activated(t, "pih", "teams", "doctor", "--live"), "Graph auth: ok as Read Fixture")
}

func (j journey) agent(name string) string {
	return filepath.Join(j.home, ".pi", "agent", name)
}

func (j journey) activated(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), commandLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", `. "$HOME/.profile"; exec "$@"`, "sh"}, args...)...)
	cmd.Dir, cmd.Env = j.home, j.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (j journey) checkConversation(t *testing.T, s fixtures) {
	t.Helper()
	probe := filepath.Join(j.home, "process-probe.mjs")
	write(t, probe, processProbe)
	contains(t, j.activated(t, "pi", "-p", "--offline", "--extension", probe, prompt), answer)
	j.checkLauncher(t)
	history := j.activated(t, "pih", "history", "list")
	contains(t, history, prompt)
	sessions, err := filepath.Glob(j.agent("sessions/*/*.jsonl"))
	must(t, err)
	if len(sessions) != 1 {
		t.Fatalf("expected one persisted session, got %v", sessions)
	}
	contains(t, read(t, sessions[0]), "pih.bridge", prompt, answer)
	s.requests.check(t, map[string]int{"/v1/chat/completions": 2})
}

const processProbe = `
import { readFileSync, writeFileSync } from "node:fs";
export default function (pi) {
    pi.on("session_start", async () => {
        writeFileSync("pi-process", readFileSync("/proc/self/cmdline"));
    });
}
`

func (j journey) checkLauncher(t *testing.T) {
	t.Helper()
	argv := strings.Split(read(t, filepath.Join(j.home, "pi-process")), "\x00")
	runtime := filepath.Join(j.bin, ".pih-runtime")
	release := strings.TrimSpace(read(t, filepath.Join(runtime, "current")))
	want := filepath.Join(runtime, release, "node", "pi-launcher", "src", "main.ts")
	if len(argv) < 2 || !strings.HasPrefix(argv[0], filepath.Join(j.root, "assets")+string(os.PathSeparator)) {
		t.Fatalf("Pi did not run with managed Node: %q", argv)
	}
	if !slices.Contains(argv[1:], want) {
		t.Fatalf("Pi did not run through %q: %q", want, argv)
	}
}

func (j journey) checkHistory(t *testing.T) {
	t.Helper()
	run := j.terminal(t, "/bin/sh", "-c", `. "$HOME/.profile"; exec pih history tui`)
	run.expect(prompt, "q")
	run.finish()
}

func (j journey) checkUpgradeAndReinstall(t *testing.T, s fixtures) {
	t.Helper()
	contains(t, j.activated(t, "pi", "update"), "Pi upgraded: 1.8.1")
	j.assertCurrent(t, "1.8.1")
	contains(t, j.activated(t, "pi", "--version"), "1.8.1")
	settings := read(t, j.agent("settings.json"))
	contains(t, settings, "pih-bridge", "selfUpdateCommand")
	profile := read(t, filepath.Join(j.home, ".profile"))
	info, err := os.Stat(filepath.Join(j.bin, "pih"))
	must(t, err)
	output := j.terminal(t, "/bin/sh", j.script).finish()
	excludes(t, output, "Use SSH proxy", "Pi credentials", "Choose a default model", "Apply recommended configuration")
	j.assertCurrent(t, "1.8.1")
	s.requests.check(t, map[string]int{"/node.tar.xz": 1, "/pi-1.8.0.tgz": 1, "/pi-1.8.1.tgz": 1})
	if settings != read(t, j.agent("settings.json")) || profile != read(t, filepath.Join(j.home, ".profile")) {
		t.Fatal("reinstall changed Pi settings or the shell profile")
	}
	after, err := os.Stat(filepath.Join(j.bin, "pih"))
	must(t, err)
	if !os.SameFile(info, after) {
		t.Fatal("reinstall replaced the identical pih binary")
	}
}

func (j journey) assertCurrent(t *testing.T, version string) {
	t.Helper()
	root := filepath.Join(j.root, "pi")
	if got := strings.TrimSpace(read(t, filepath.Join(root, "current"))); got != version {
		t.Fatalf("Pi current version = %q, want %q", got, version)
	}
	_, err := os.Stat(filepath.Join(root, "versions", version, ".ready"))
	must(t, err)
}

func contains(t *testing.T, text string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if !strings.Contains(text, fragment) {
			t.Fatalf("missing %q in:\n%s", fragment, text)
		}
	}
}

func excludes(t *testing.T, text string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if strings.Contains(text, fragment) {
			t.Fatalf("unexpected %q in transcript", fragment)
		}
	}
}

func providerManifest(w http.ResponseWriter, r *http.Request) {
	base := "http://" + r.Host
	writeJSON(w, provider.Manifest{
		SchemaVersion: 1, ID: "fixture", Name: "Fixture", Version: "1",
		API: "openai-completions", BaseURL: base + "/v1", Origins: []string{base},
		Secret:      provider.Secret{Name: "fixture-key", Hint: "Enter the fixture key"},
		Models:      []provider.Model{{ID: "chat", Name: "Fixture Chat", ContextWindow: 4096, MaxTokens: 64, Input: []string{"text"}}},
		Recommended: []string{"chat"}, DefaultModel: "chat", DefaultThinkingLevel: "off",
		Probe: provider.Probe{List: base + "/v1/models", Generate: []string{"chat"}},
	})
}

func writeJSON(w http.ResponseWriter, content any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(content); err != nil {
		panic(fmt.Errorf("encode fixture response: %w", err))
	}
}
