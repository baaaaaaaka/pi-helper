package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

func TestRunDefaultsToPi(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "RUN-DEFAULT-PI", harness.Options{
		Guarantees: []string{"UX:D2"},
		Title:      "pih run -- starts the Pi CLI with no extra arguments",
		NoStart:    true,
		Golden:     harness.GoldenOptions{Skip: "The default command is defined by the Pi UX contract"},
	})
	root := filepath.Join(s.Env.Root, "fixture-pi")
	dir := filepath.Join(root, "bundle")
	testOK(t, os.MkdirAll(dir, 0o700))
	testOK(t, os.WriteFile(filepath.Join(dir, "cli.js"), []byte("console.log('fixture Pi CLI', JSON.stringify(process.argv.slice(2)))\n"), 0o600))
	launcher := filepath.Join(root, "node", "pi-launcher", "src", "main.ts")
	testOK(t, os.MkdirAll(filepath.Dir(launcher), 0o700))
	testOK(t, os.WriteFile(launcher, []byte("import '../../../bundle/cli.js'\n"), 0o600))
	env := map[string]string{"PIH_PI_ENTRY": filepath.Join(root, "index.js"),
		"PIH_EGRESS_DIR": filepath.Join(root, "node", "pih-control", "src")}
	result := s.RunCLIAs(commandLimit, harness.CLIAs{Env: env}, "run", "--")
	s.Check("the default program is Pi with no arguments", result.Code == 0 && strings.TrimSpace(result.Stdout) == "fixture Pi CLI []", "fixture Pi CLI []", result.Combined)
}

func TestHistoryCLIListsPiSessions(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "HISTORY-PI", harness.Options{
		Guarantees: []string{"UX:E1", "UX:附录A/历史 TUI"},
		Title:      "history list displays the Pi session and omits the cxp session",
		NoStart:    true,
		Golden:     harness.GoldenOptions{Skip: "The two history formats are specific to the Pi UX contract"},
	})
	dir := s.Env.WorkDir(t, "pi-native")
	local := seedLocalSession(s, 1, dir, dashboardFixtureTime(), "Pi history probe", "Pi history answer")
	codexDir := filepath.Join(s.Env.Home, ".codex", "sessions", "2026", "01", "01")
	testOK(t, os.MkdirAll(codexDir, 0o700))
	old := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":\"historical-codex-session\",\"cwd\":%q}}\n", dir)
	testOK(t, os.WriteFile(filepath.Join(codexDir, "rollout-codex.jsonl"), []byte(old), 0o600))
	out, code := s.RunCLI(commandLimit, "history", "list")
	s.Check("history lists only native Pi sessions", code == 0 && strings.Contains(out, local.id) &&
		!strings.Contains(out, "historical-codex-session"), local.id, out)
}
