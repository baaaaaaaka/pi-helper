package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp turns/r20_cancel_test.go
func TestR20_R33_CancelRunningTurn(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "R-20-33", harness.Options{
		Guarantees: []string{"R-20", "R-33", "F-TRN-3", "UX:附录A/Teams 交互"},
		Title:      "cancel of a running turn is visible and final; next message works",
		Budget:     90 * time.Second,
	})
	modelCount(s, 2)
	stuck, next := s.Token("stuck"), s.Token("next")
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r20")

	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text("LATE-ANSWER-SHOULD-NOT-APPEAR "+stuck))
	post(s, work.ID, "Long running "+stuck)
	awaitBarrier(s, gate)
	// `last` selects the running turn when nothing is queued (F-TRN-3).
	post(s, work.ID, "helper cancel last")
	cancelledInPi := s.WaitFor("interrupt cancels the Pi stream", commandLimit, func() (bool, string) {
		return s.Model.InFlight() == 0, "model connection still active"
	})
	// The command's reply and the turn's terminal notice, in this order;
	// the next prompt follows both, so the transcript is fixed.
	// v0.1.20's texts (cancelTurnCommandForScope, B:9490).
	const ack, cancelled = "cancel requested for running turn", "Pi request canceled."
	terminal := s.WaitFor("cancel reply and terminal notice for the cancelled turn", 30*time.Second, func() (bool, string) {
		a, c := len(s.SUTMessagesContaining(work.ID, ack)), len(s.SUTMessagesContaining(work.ID, cancelled))
		return a > 0 && c > 0, fmt.Sprintf("%q x%d, %q x%d", ack, a, cancelled, c)
	})
	// Even if the fake model were released now, the cancelled turn must not
	// post an answer.
	gate.Release()
	answerPrompt(s, work.ID, "Next request "+next, next)
	awaitMessage(s, control.ID, next)

	tr := s.Transcript(work.ID, 30)
	s.Check("R-20 interrupt reaches the running Pi turn", cancelledInPi, "model stream canceled", fmt.Sprint(cancelledInPi))
	checkCancelReply(s, work.ID, stuck, ack, cancelled, terminal)
	s.Check("R-20 the next message still works", countPrompts(s, next) == 1, "answered once", fmt.Sprint(countPrompts(s, next)), tr...)
	s.Check("R-3 cancelled prompt not re-run", countPrompts(s, stuck) == 1, "1 call", fmt.Sprint(countPrompts(s, stuck)))
}

func checkCancelReply(s *scenario, chatID, stuck, ack, cancelled string, terminal bool) {
	tr := s.Transcript(chatID, 30)
	replyAt, noticeAt := -1, -1
	for i, m := range s.SUTMessages(chatID) {
		switch txt := m.PlainText(); {
		case replyAt < 0 && strings.Contains(txt, ack):
			replyAt = i
		case noticeAt < 0 && strings.Contains(txt, cancelled):
			noticeAt = i
		}
	}
	s.Check("R-20 the cancel reply precedes the terminal notice", replyAt >= 0 && replyAt < noticeAt, "reply first",
		fmt.Sprintf("reply at %d, %q at %d", replyAt, cancelled, noticeAt), tr...)
	s.Check("R-33 cancelled turn has a visible terminal state", terminal, fmt.Sprintf("%q posted", cancelled), map[bool]string{true: "posted", false: "missing"}[terminal], tr...)
	reply := ""
	if rs := s.SUTMessagesContaining(chatID, ack); len(rs) > 0 {
		reply = harness.NormalizeSpace(rs[0].PlainText())
	}
	named := strings.Contains(reply, "Prompt being canceled:") && strings.Contains(reply, "Long running "+stuck) && strings.Contains(reply, "No other prompts are queued.")
	s.Check("F-TRN-3 the cancel reply names the cancelled prompt and what remains queued", named, "names the prompt; no other prompts queued", reply, tr...)
	late := len(s.SUTMessagesContaining(chatID, "LATE-ANSWER"))
	s.Check("R-20 no answer is posted for the cancelled turn", late == 0, "0", fmt.Sprint(late))
}
