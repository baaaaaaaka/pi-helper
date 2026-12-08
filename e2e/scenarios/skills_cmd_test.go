package scenarios

import (
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/commands_test.go
func TestSkills(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-SKILLS", harness.Options{
		Guarantees: []string{"cmd-skills", "UX:G4"},
		Title:      "`skills` lists skill subscriptions; push reviews in the chat; remove points to the local CLI",
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "skills")
	ctl, ok := command(s, control.ID, "skills", "subscription")
	s.Check("`skills` in the control chat lists subscriptions", ok && strings.Contains(strings.ToLower(ctl), "no skill subscriptions"),
		"\"No skill subscriptions\"", clip(ctl, 160))
	wk, ok := command(s, work.ID, "helper skills", "subscription")
	s.Check("`helper skills` in a work chat lists subscriptions", ok && strings.Contains(strings.ToLower(wk), "no skill subscriptions"),
		"\"No skill subscriptions\"", clip(wk, 160))
	push, ok := command(s, work.ID, "helper skills push", "No local skill changes to push.")
	s.Check("`helper skills push` reviews in the chat (nothing to push)", ok, "\"No local skill changes to push.\"", clip(push, 160))
	rm, ok := command(s, work.ID, "helper skills remove demo", "pih skills remove")
	s.Check("`helper skills remove` points to the local CLI", ok, "\"pih skills remove\"", clip(rm, 160))
}
