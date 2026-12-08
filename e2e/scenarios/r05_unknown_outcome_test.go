package scenarios

import (
	"fmt"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp faults/r05_unknown_outcome_test.go
func TestR05_LostResponseNeverReposted(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "faults", "R-5", harness.Options{
		Guarantees: []string{"R-5", "R-1", "R-2"},
		Title:      "final POST with unknown outcome is not auto-replayed; turn state visible",
		Budget:     120 * time.Second,
	})

	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r05-lost")

	// Part 1: accepted but response lost.
	tok := s.Token("lost")
	lost := s.Graph.AddFault(fakegraph.Fault{
		Name: "final-accepted-response-lost", Kind: fakegraph.FaultAcceptedLost,
		Method: "POST", ChatID: work.ID, Match: answerPostMatcher(tok), Times: 1,
	})
	answerPrompt(s, work.ID, "Answer me "+tok, tok)
	s.WaitFor("lossy final POST attempted", commandLimit, func() (bool, string) {
		return lost.Fired() > 0, "fault not fired"
	})
	pollAfter(s, work.ID)
	tok2 := s.Token("after")
	answerPrompt(s, work.ID, "Next question "+tok2, tok2)
	awaitMessage(s, control.ID, tok2)
	modelCount(s, 2)
	copies := len(s.SUTMessagesContaining(work.ID, answerFor(tok)))
	posts := answerPosts(s, work.ID, tok)
	var postEvidence []string
	for _, p := range posts {
		postEvidence = append(postEvidence, p.String())
	}
	transcript := s.Transcript(work.ID, 30)
	s.Check("R-5a lost-response final is POSTed exactly once", len(posts) == 1, "1 POST attempt", fmt.Sprintf("%d POST attempts", len(posts)), postEvidence...)
	s.Check("R-2 exactly one copy of the answer in the chat", copies == 1, "1 copy", fmt.Sprintf("%d copies", copies), transcript...)
	s.Check("R-3 Pi ran once for the prompt", countPrompts(s, tok) == 1, "1", fmt.Sprint(countPrompts(s, tok)))
	s.Check("R-5a chat keeps working after an unknown-outcome POST",
		len(s.SUTMessagesContaining(work.ID, "E2EANSWER")) >= 2 && countPrompts(s, tok2) == 1,
		"next prompt answered once", fmt.Sprintf("%d calls for next prompt", countPrompts(s, tok2)), transcript...)

}
