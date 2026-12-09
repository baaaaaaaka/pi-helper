package cli

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestTeamsChildCannotUninstallService(t *testing.T) {
	t.Setenv("PIH_TEAMS_CHILD", "1")
	// If the guard is bypassed, service setup must stop before any OS command.
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	var out bytes.Buffer
	code := Execute(t.Context(), []string{"teams", "service", "uninstall"}, nil, &out, &out)
	if code == 0 || !strings.Contains(out.String(), "refusing to uninstall the Teams service") {
		t.Fatalf("uninstall from Teams child: %d: %s", code, &out)
	}
}

func TestPiEgressUsesNodeModuleSpecifier(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "with spaces #")
	t.Setenv("PIH_EGRESS_DIR", dir)
	writePiLaunchFixture(t, filepath.Join(dir, "egress-preload.ts"), "globalThis.fixtureLoaded = true;", 0o600)
	r := cliRuntime{configPath: filepath.Join(dir, "config.sqlite"), proxyURL: "http://127.0.0.1:1"}
	flags, _, stop, err := r.piEgress(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stop(); err != nil {
			t.Error(err)
		}
	})
	if !strings.HasPrefix(flags[len(flags)-1], "file:///") {
		t.Fatalf("Node --import specifier = %q", flags)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required to verify import")
	}
	out, err := exec.CommandContext(t.Context(), node, "--import", flags[len(flags)-1], "--eval", "if (!globalThis.fixtureLoaded) process.exit(1)").CombinedOutput()
	if err != nil {
		t.Fatalf("Node could not import the egress file URL: %v\n%s", err, out)
	}
}

func TestAPIKeyLoginReclaimsAbandonedStage(t *testing.T) {
	dir := t.TempDir()
	abandoned := filepath.Join(dir, ".login-12345", "auth.json")
	writePiLaunchFixture(t, abandoned, "synthetic credential", 0o600)
	r := cliRuntime{agentDir: dir, configPath: filepath.Join(dir, "config.sqlite")}
	cmd := new(cobra.Command)
	cmd.SetContext(t.Context())
	// The subprocess is deliberately unavailable. Cleanup must happen before it starts.
	if err := r.loginAPIKey(cmd, "fixture"); err == nil {
		t.Fatal("expected failure from missing Pi executable")
	}
	if _, err := os.Stat(abandoned); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned stage: %v", err)
	}
}

func TestWindowsExternalPiGlobalPrefix(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "node_modules", filepath.FromSlash(piModule), "dist", "bundle", "cli.js")
	shim := filepath.Join(dir, "pi.cmd")
	writePiLaunchFixture(t, shim, "@echo off", 0o600)
	writePiLaunchFixture(t, entry, "// Pi entry", 0o600)
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{shim, entry} {
		if got, err := externalPiPrefix(target, "windows"); err != nil || got != want {
			t.Errorf("prefix of %s = %q, %v", target, got, err)
		}
	}
}

func TestPiLoginProbeAcceptsAnotherChatModel(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required for the SDK fixture")
	}
	dir := t.TempDir()
	entry := filepath.Join(dir, "fixture.mjs")
	writePiLaunchFixture(t, entry, `
export class ProjectTrustStore { get() { return true; } }
export const SettingsManager = { create: () => ({
 drainErrors: () => [], getGlobalSettings: () => ({})
}) };
export const ModelRuntime = { create: async () => ({
 getAvailable: async () => [
  { provider: "fixture", id: "denied" },
  { provider: "fixture", id: "allowed" }
 ],
 completeSimple: async ({ id }) => ({ stopReason: id === "allowed" ? "stop" : "error" })
}) };
`, 0o600)
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "--eval", piSetupScript, "--", entry, dir, "probe-key", "fixture", filepath.Join(dir, "auth.json"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("probe key with one accessible model: %v\n%s", err, out)
	}
}
