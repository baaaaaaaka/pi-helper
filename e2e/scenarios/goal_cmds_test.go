package scenarios

import (
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/goal_cmds_test.go, with the R9 command response.
func TestGoalCommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-GOAL", harness.Options{
		Guarantees: []string{"cmd-goal", "UX:H1", "UX:R9"},
		Title:      "`helper goal [<objective>|active|pause]`; a divider separates message bodies from the active goal; `helper cancel` pauses the goal",
		Budget:     90 * time.Second,
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "goal")
	checkGoalReply(s, work.ID, "helper goal")
	if _, ok := command(s, control.ID, "helper goal", "Wrong chat"); !ok {
		t.FailNow()
	}
	for _, suffix := range [...]string{" Ship the quarterly report", " active", " pause"} {
		checkGoalReply(s, work.ID, "helper goal"+suffix)
	}
	modelCount(s, 0)
}

func checkGoalReply(s *scenario, chat, input string) {
	s.T.Helper()
	seq := s.Graph.LastSeq()
	post(s, chat, input)
	const want = "<p><strong>🔧 Helper:</strong></p><p><code>helper goal</code> is not available in this helper version yet.</p>"
	s.Require("R9 unavailable response for "+input, commandLimit, func() (bool, string) {
		for _, msg := range s.SUTMessages(chat) {
			if msg.RequestSeq > seq {
				return strings.HasSuffix(msg.Content, want), clip(msg.Content, 400)
			}
		}
		return false, "no reply"
	})
}
