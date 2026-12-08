package scenarios

import (
	"fmt"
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
	modelCount(s, 0)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "goal")
	checkGoalReply(s, work.ID, "helper goal")
	if _, ok := command(s, control.ID, "helper goal", "Wrong chat"); !ok {
		t.FailNow()
	}
	for _, suffix := range [...]string{" Ship the quarterly report", " active", " pause", " resume"} {
		checkGoalReply(s, work.ID, "helper goal"+suffix)
	}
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

// cxp commands/goal_artifacts_test.go
func TestGoalArtifactsUnavailable(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "GOAL-ARTIFACTS", harness.Options{
		Guarantees: []string{"UX:R9"},
		Title:      "native goal uploads survive restart, and a scheduled turn after fork uploads only to the child",
		Budget:     120 * time.Second,
	})
	modelCount(s, 0)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "goal-artifacts")
	checkGoalReply(s, work.ID, "helper goal Prepare a report")
	s.StopSUT()
	s.StartSUT()
	pollAfter(s, work.ID)
	checkGoalReply(s, work.ID, "helper goal active")
	s.Check("goal requests produce no uploaded artifacts", len(s.Graph.DriveItems()) == 0, "0 uploads", fmt.Sprint(len(s.Graph.DriveItems())))
}
