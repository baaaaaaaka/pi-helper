package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp crash/r05a_crash_after_accept_test.go
func TestR05a_CrashAfterPostAccepted(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "crash", "R-5a-crash", harness.Options{
		Guarantees: []string{"R-5a", "R-1", "R-2", "R-7"},
		Title:      "SIGKILL between Graph accepting the final and the helper recording it: never re-posted, never echoed",
		Budget:     120 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r05a-crash")

	tok := s.Token("final")
	hold := s.Graph.AddFault(fakegraph.Fault{
		Name:   "accept-then-hold",
		Kind:   fakegraph.FaultAcceptedHold,
		Method: "POST",
		ChatID: work.ID,
		Match:  answerPostMatcher(tok),
		Times:  1,
	})
	enqueue(s, fakemodel.Text(answerFor(tok)))
	post(s, work.ID, "Question "+tok)
	s.Require("final POST accepted by Graph and held", commandLimit, func() (bool, string) {
		return hold.Fired() == 1 && len(s.SUTMessagesContaining(work.ID, answerFor(tok))) == 1, fmt.Sprintf("fired=%d", hold.Fired())
	})
	s.CrashSUT()
	s.StartSUT()

	// Give the restarted helper time to reconcile, then prove the chat is
	// alive with a second prompt.
	tok2 := s.Token("after")
	if _, ok := s.WaitPolled(work.ID, s.Graph.LastSeq(), 30*time.Second); ok {
		enqueue(s, fakemodel.Text(answerFor(tok2)))
		post(s, work.ID, "Second question "+tok2)
		awaitMessage(s, work.ID, answerFor(tok2))
		awaitMessage(s, control.ID, tok2)
	}

	tr := s.Transcript(work.ID, 25)
	posts := answerPosts(s, work.ID, tok)
	var outcomes []string
	for _, p := range posts {
		outcomes = append(outcomes, fmt.Sprintf("#%d %s inst=%s", p.Seq, p.Outcome, p.Instance))
	}
	s.Check("R-5a the accepted final is never POSTed again", len(posts) == 1, "1 POST carrying the final",
		fmt.Sprintf("%d: %s", len(posts), strings.Join(outcomes, ", ")), tr...)
	copies := len(s.SUTMessagesContaining(work.ID, answerFor(tok)))
	s.Check("R-1/R-2 the final is visible exactly once", copies == 1, "1 copy", fmt.Sprint(copies))
	s.Check("R-7 the helper's own unrecorded message is not treated as input", countPrompts(s, tok) == 1, "1 Pi call for the prompt", fmt.Sprint(countPrompts(s, tok)))
	n2 := countPrompts(s, tok2)
	s.Check("R-5a the chat keeps working after the crash", n2 == 1 && len(answerPosts(s, work.ID, tok2)) == 1, "next prompt answered once",
		fmt.Sprintf("calls=%d posts=%d", n2, len(answerPosts(s, work.ID, tok2))))
}
