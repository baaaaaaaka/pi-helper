package scenarios

import (
	"fmt"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp lifecycle/restart_drain_test.go
func TestHelperRestartDrain(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "lifecycle", "RESTART-DRAIN", harness.Options{
		Guarantees: []string{"F-CTL-11", "R-18", "F-SVC-10"},
		Title:      "`helper restart` confirms; `now` waits for running work and saves new prompts for after the restart; `force` restarts at once",
		Budget:     180 * time.Second,
		Invariants: harness.Invariants{GenerationCPUBudgets: []time.Duration{
			3 * time.Second,         // starts the first Pi host in chat A
			4250 * time.Millisecond, // starts hosts in both chats
			3 * time.Second,         // reopens chat A after the forced restart
		}},
	})
	modelCount(s, 4)
	long, held := s.Token("long"), s.Token("held")
	control := readyControlChat(s)
	a, _ := newWorkChat(s, control, "drain-a")
	b, _ := newWorkChat(s, control, "drain-b")
	old := s.SUT.Instance()
	expectCommand(s, control.ID, "helper restart", "Helper restart", "To restart, send: helper restart now", "helper restart force")
	s.Check("the bare command keeps the same process", s.SUT.Instance() == old, old, s.SUT.Instance())

	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text(answerFor(long)))
	post(s, a.ID, "Long job "+long)
	checkModelPrompt(s, 1, long)
	expectCommand(s, control.ID, "helper restart now", "Pi work is still active", "I will restart the helper when the running work finishes")
	enqueue(s, fakemodel.Text(answerFor(held)))
	post(s, b.ID, "Held job "+held)
	waitPromptConfirmation(s, b.ID, "I saved this message", commandLimit)
	s.Check("the saved turn does not start while work is active", countPrompts(s, held) == 0 && s.SUT.Instance() == old,
		"0 calls, same process", fmt.Sprintf("%d calls, instance %s", countPrompts(s, held), s.SUT.Instance()))
	gate.Release()
	awaitMessage(s, a.ID, answerFor(long))
	assertSingleFinal(s, a.ID, long)
	waitRestartNotice(s, control.ID, old, 1)
	checkModelPrompt(s, 2, held)
	msg, ok := s.WaitSUTMessage(b.ID, answerFor(held), commandLimit)
	s.Check("the saved turn finishes in the new process", ok && msg.Instance != old, "new instance", msg.Instance)
	assertSingleFinal(s, b.ID, held)
	checkForcedRestart(s, control.ID, a.ID)
}

func checkForcedRestart(s *scenario, control, work string) {
	s.T.Helper()
	forced, after := s.Token("forced"), s.Token("after")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	old := s.SUT.Instance()
	enqueue(s, gate, fakemodel.Text(answerFor(forced)))
	post(s, work, "Forced job "+forced)
	checkModelPrompt(s, 3, forced)
	expectCommand(s, control, "helper restart force", "Helper restart scheduled")
	waitRestartNotice(s, control, old, 2)
	awaitMessage(s, work, "Pi request interrupted")
	s.Check("one interruption and one attempt for the forced turn",
		len(s.SUTMessagesContaining(work, "Pi request interrupted")) == 1 && countPrompts(s, forced) == 1,
		"1 notice, 1 model call", fmt.Sprintf("%d notices, %d calls", len(s.SUTMessagesContaining(work, "Pi request interrupted")), countPrompts(s, forced)))
	answerPrompt(s, work, "After the restart "+after, after)
}

func waitRestartNotice(s *scenario, chat, old string, count int) {
	s.T.Helper()
	s.Require("one restart notice from a new process", startupLimit, func() (bool, string) {
		replies := s.SUTMessagesContaining(chat, "Helper restart completed")
		return len(replies) == count && replies[count-1].Instance != old,
			fmt.Sprintf("%d notices, old instance %s", len(replies), old)
	})
}
