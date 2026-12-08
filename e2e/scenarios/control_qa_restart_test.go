package scenarios

import (
	"fmt"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/control_qa_test.go
const controlQuestionAck = "Pi received your control-chat question."

func TestControlQuestionAcrossRestart(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CTL-QA-RESTART", harness.Options{
		Guarantees: []string{"F-CTL-10"},
		Title:      "a control question sent while the helper is down is acknowledged and answered exactly once",
		Budget:     150 * time.Second,
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	s.StopSUT()
	q := s.Token("down")
	post(s, control.ID, "what is the status of "+q+"?")
	enqueue(s, fakemodel.Text(answerFor(q)))
	s.StartSUT()
	_, answered := s.WaitSUTMessage(control.ID, answerFor(q), commandLimit)
	s.StopSUT()
	s.StartSUT()
	if _, ok := s.WaitPolled(control.ID, s.Graph.LastSeq(), 30*time.Second); ok {
		s.Settle(4*time.Second, 15*time.Second)
	}
	calls := countPrompts(s, q)
	acks := len(promptConfirmations(s, control.ID, controlQuestionAck))
	answers := 0
	if calls == 1 {
		answers = countIn(s, control.ID, answerFor(q))
	}
	s.Check("the question runs exactly once", answered && calls == 1, "1 call", fmt.Sprint(calls), s.Transcript(control.ID, 10)...)
	s.Check("one ACK and one answer", acks == 1 && answers == 1, "1 ACK, 1 answer", fmt.Sprintf("%d ACKs, %d answers", acks, answers))
}
