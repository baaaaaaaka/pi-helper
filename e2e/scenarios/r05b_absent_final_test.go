package scenarios

import (
	"fmt"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp faults/r05b_absent_final_test.go
func TestR05b_UnconfirmedFinalRetained(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "faults", "R-5b", harness.Options{Guarantees: []string{"R-5", "R-1", "R-2"}, Title: "an unconfirmed final is retained across restart without blind resend; the same chat and other chats continue", Budget: 100 * time.Second})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "unconfirmed")
	tok := s.Token("absent")
	fault := s.Graph.AddFault(fakegraph.Fault{Name: "final-reset-before-accept", Kind: fakegraph.FaultDropBeforeAccept, Method: "POST", ChatID: work.ID, Match: answerPostMatcher(tok), Times: 1})
	enqueue(s, fakemodel.Text(answerFor(tok)))
	post(s, work.ID, "Answer me "+tok)
	s.Require("control reports unconfirmed delivery", 45*time.Second, func() (bool, string) {
		return len(s.SUTMessagesContaining(control.ID, "Delivery unconfirmed")) == 1, "no warning"
	})
	modelCount(s, 3)
	s.Check("the ambiguous send was attempted once", fault.Fired() == 1 && len(answerPosts(s, work.ID, tok)) == 1, "1 POST", fmt.Sprint(len(answerPosts(s, work.ID, tok))))
	s.StopSUT()
	s.StartSUT()
	post(s, work.ID, "helper status")
	s.Require("same chat reports retained unknown", 30*time.Second, func() (bool, string) {
		return len(s.SUTMessagesContaining(work.ID, "1 unconfirmed")) == 1, "status pending"
	})
	following := s.Token("following")
	answerPrompt(s, work.ID, "Next request "+following, following)
	s.Check("same chat executes and answers once", countPrompts(s, following) == 1, "one execution", fmt.Sprint(countPrompts(s, following)))
	// Completion publication and the next control command are asynchronous.
	// Wait for this request's notice so their transcript order is deliberate.
	s.Require("following completion notice arrives", 30*time.Second, func() (bool, string) {
		return len(s.SUTMessagesContaining(control.ID, following)) == 1, "completion notice pending"
	})
	other, _ := newWorkChat(s, control, "other-delivery")
	next := s.Token("unrelated")
	enqueue(s, fakemodel.Text(answerFor(next)))
	post(s, other.ID, "Answer independently "+next)
	s.Require("other chats can answer", 30*time.Second, func() (bool, string) { return len(answerPosts(s, other.ID, next)) > 0, "other answer pending" })
	awaitMessage(s, control.ID, next)
	s.Check("restart does not resend ambiguous content", len(answerPosts(s, work.ID, tok)) == 1, "1 POST", fmt.Sprint(len(answerPosts(s, work.ID, tok))))
	s.Check("missing original remains absent", len(s.SUTMessagesContaining(work.ID, answerFor(tok))) == 0, "no original delivered", "check transcript", s.Transcript(work.ID, 8)...)
	s.Check("original task never reruns", countPrompts(s, tok) == 1, "one execution", fmt.Sprint(countPrompts(s, tok)))
	s.Check("no duplicate warning", len(s.SUTMessagesContaining(control.ID, "Delivery unconfirmed")) == 1, "1 warning", fmt.Sprint(len(s.SUTMessagesContaining(control.ID, "Delivery unconfirmed"))))
}
