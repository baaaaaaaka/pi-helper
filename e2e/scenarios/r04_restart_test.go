package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp restart/r04_restart_test.go (R-4, R-29).
func TestR04_R29_RestartPreservesWork(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "restart", "R-4-29", harness.Options{
		Guarantees: []string{"R-4", "R-29", "R-5", "R-3", "F-TRN-5"},
		Title:      "queued and down-time messages survive a restart exactly once; running turn not re-run",
		Budget:     120 * time.Second,
	})
	modelCount(s, 3)
	tokA, tokB, tokC := s.Token("running"), s.Token("queued"), s.Token("whiledown")
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r04")

	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text(answerFor(tokA)))
	post(s, work.ID, "Long task "+tokA)
	awaitBarrier(s, gate)
	post(s, work.ID, "helper queue Follow-up "+tokB)
	if !waitPromptConfirmation(s, work.ID, "Queued.", commandLimit) {
		t.FailNow()
	}
	s.StopSUT()
	post(s, work.ID, "helper queue Sent while helper is down "+tokC)
	enqueue(s, fakemodel.Text(answerFor(tokB)))
	enqueue(s, fakemodel.Text(answerFor(tokC)))
	s.StartSUT()
	for i, tok := range [...]string{tokA, tokB, tokC} {
		text := modelPrompt(s, modelRequest(s, i+1))
		s.Check("Pi runs A, then B and C after restart", strings.Contains(text, tok), tok, clip(text, 160))
		if i > 0 {
			awaitMessage(s, work.ID, answerFor(tok))
			awaitMessage(s, control.ID, tok)
		}
	}
	s.StopSUT()
	s.StartSUT()
	pollAfter(s, work.ID)
	assertAnswerOrder(s, work.ID, []string{tokB, tokC})
	s.Check("the interrupted turn has no final", len(s.SUTMessagesContaining(work.ID, answerFor(tokA))) == 0, "no final for A", fmt.Sprint(s.Transcript(work.ID, 15)))
	assertInterrupted(s, work.ID)
}

func assertInterrupted(s *scenario, chat string) {
	const interrupted = "Pi request interrupted before the helper could confirm a final answer."
	const didNotRun = "The previous request did not run: the helper stopped before Pi accepted it."
	n := len(s.SUTMessagesContaining(chat, interrupted)) + len(s.SUTMessagesContaining(chat, didNotRun))
	s.Check("R-33/F-TRN-5 interrupted turn A is reported once", n == 1, "1 interruption notice", fmt.Sprint(n), s.Transcript(chat, 20)...)
}
