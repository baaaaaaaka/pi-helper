package scenarios

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp chats/duplicate_edges_test.go
func TestDuplicateGuardEdges(t *testing.T) {
	harness.Parallel(t)
	var advance atomic.Int64
	now := func() time.Time { return time.Now().Add(time.Duration(advance.Load())) }
	const window = 40 * time.Second
	advance.Store(-int64(window + time.Second))
	s := newScenario(t, "chats", "DUP-EDGE", harness.Options{
		Guarantees: []string{"F-WRK-dup", "R-3", "R-1"}, Budget: 100 * time.Second, Graph: fakegraph.Options{Now: now},
		Seam:  harness.Seam{Knobs: map[string]string{"DuplicateFor": window.String()}},
		Title: "duplicate guard: repeat after the window runs; repeat of a failed prompt runs; same caption with a different image runs; other chat runs; plain repeat is ignored",
	})
	modelCount(s, 7)
	failed := s.Token("fails")
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "dupedge")
	other, _ := newWorkChat(s, control, "dupother")
	plain := s.Token("plain")
	prompt := "Plain repeat " + plain
	answerPrompt(s, work.ID, prompt, plain)
	awaitMessage(s, control.ID, plain)
	post(s, work.ID, prompt)
	ignored := waitPromptConfirmation(s, work.ID, "Duplicate request ignored", commandLimit)
	s.Check("one notice and no repeat within the window", ignored && countPrompts(s, plain) == 1 &&
		len(promptConfirmations(s, work.ID, "Duplicate request ignored")) == 1, "1 notice, 1 turn", lastSUT(s, work.ID))
	answerPrompt(s, other.ID, prompt, plain)
	s.Check("the same text in another chat runs", countPrompts(s, plain) == 2, "2 turns", fmt.Sprint(countPrompts(s, plain)))
	advance.Store(0)
	repeated := "E2EANSWER-2 answer for " + plain
	enqueue(s, fakemodel.Text(repeated))
	post(s, work.ID, prompt)
	s.Require("the repeated answer is posted", commandLimit, func() (bool, string) {
		n := countIn(s, work.ID, repeated)
		return n == 1, fmt.Sprint(n)
	})
	s.Check("the repeat after the window runs", countPrompts(s, plain) == 3, "3 turns", fmt.Sprint(countPrompts(s, plain)))
	checkDuplicateFailureAndImage(s, work.ID, failed)
}

func checkDuplicateFailureAndImage(s *scenario, chat, failed string) {
	s.T.Helper()
	count := func() int { return len(promptConfirmations(s, chat, "Duplicate request ignored")) }
	before := count()
	testOK(s.T, s.Model.Enqueue(fakemodel.Reply{Status: 400, Error: "scripted failure"}))
	post(s, chat, "This one fails first "+failed)
	awaitMessage(s, chat, "scripted failure")
	answerPrompt(s, chat, "This one fails first "+failed, failed)
	s.Check("resending a failed prompt runs within the window", countPrompts(s, failed) == 2 && count() == before, "2 turns, no new duplicate notice", lastSUT(s, chat))
	token := s.Token("image")
	for i, image := range [...][]byte{tinyPNG(), append(tinyPNG(), "second screenshot"...)} {
		answer := fmt.Sprintf("E2EANSWER-%d answer for %s", i+1, token)
		enqueue(s, fakemodel.Text(answer))
		_, err := s.Graph.PostImageAsUser(chat, "Look at this "+token, image)
		testOK(s.T, err)
		s.Require("the image answer is posted", commandLimit, func() (bool, string) {
			n := countIn(s, chat, answer)
			return n == 1, fmt.Sprint(n)
		})
	}
	s.Check("a different image with the same caption runs", countPrompts(s, token) == 2 && count() == before, "2 image turns, no new duplicate notice", lastSUT(s, chat))
}
