package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/removed_commands_test.go
func TestRemovedTeamsCommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "DELETED-CMDS", harness.Options{
		Guarantees: []string{"removed-commands", "UX:J2"},
		Title:      "`helper restore-thread`, `helper reload`, `helper model provider|catalog`, control `reload`: refused with a pointer to help, no Codex turn",
		Budget:     90 * time.Second,
	})
	modelCount(s, 0)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "removed")

	for _, c := range []struct{ chat, text, want string }{
		{work.ID, "helper restore-thread", "unknown work chat command"},
		{work.ID, "helper reload", "unknown work chat command"},
		{work.ID, "helper model provider", "Unknown model"},
		{work.ID, "helper model catalog", "Unknown model"},
		{control.ID, "reload", "unknown control command"},
		{control.ID, "restore-thread", "unknown control command"},
	} {
		got, ok := command(s, c.chat, c.text, c.want)
		s.Check(fmt.Sprintf("`%s` is refused", c.text), ok, c.want, clip(got, 160))
	}

}

func TestRemovedCLICommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "DELETED-CLI", harness.Options{
		Guarantees: []string{"removed-commands", "UX:J2"},
		Title:      "`cxp teams recover|probe-chat|drain`, `auth file-write`, `path mode captured-terminal|service`: unknown; auth read commands work; kept `path mode account-default` works",
		Budget:     60 * time.Second,
		NoStart:    true,
	})
	for _, args := range [][]string{
		{"teams", "recover"},
		{"teams", "probe-chat"},
		{"teams", "drain"},
		{"teams", "auth", "file-write"},
		{"teams", "path", "mode", "captured-terminal"},
		{"teams", "path", "mode", "service"},
	} {
		out, code := s.RunCLI(20*time.Second, args...)
		low := strings.ToLower(out)
		s.Check(fmt.Sprintf("`pih %s` is gone", strings.Join(args, " ")),
			code != 0 && (strings.Contains(low, "unknown") || strings.Contains(low, "accepts 0 arg")),
			"non-zero exit, unknown", fmt.Sprintf("exit %d: %s", code, clip(out, 160)))
	}
	out, code := s.RunCLI(20*time.Second, "teams", "auth", "read")
	s.Check("restored `pih teams auth read` works", code == 0 && strings.Contains(out, "Authenticated read access"),
		"exit 0 and signs in", fmt.Sprintf("exit %d: %s", code, clip(out, 160)))
	out, code = s.RunCLI(20*time.Second, "teams", "auth", "read-status")
	s.Check("restored `pih teams auth read-status` works", code == 0 && strings.Contains(out, "Teams read auth:"),
		"exit 0 and reports cache state", fmt.Sprintf("exit %d: %s", code, clip(out, 160)))
	out, code = s.RunCLI(20*time.Second, "teams", "path", "mode", "account-default")
	s.Check("kept `pih teams path mode account-default` works", code == 0, "exit 0", fmt.Sprintf("exit %d: %s", code, clip(out, 160)))
}
