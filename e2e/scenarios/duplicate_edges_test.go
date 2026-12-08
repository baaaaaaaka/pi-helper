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
		Guarantees: []string{"F-WRK-dup", "R-3"}, Budget: 100 * time.Second, Graph: fakegraph.Options{Now: now},
		Seam:  harness.Seam{Knobs: map[string]string{"DuplicateFor": window.String()}},
		Title: "duplicates are scoped by age, chat, outcome and image contents",
	})
	modelCount(s, 7)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "dup-edge")
	other, _ := newWorkChat(s, control, "dup-other")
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
	enqueue(s, fakemodel.Text("Repeated after window "+plain))
	post(s, work.ID, prompt)
	awaitMessage(s, work.ID, "Repeated after window "+plain)
	s.Check("the repeat after the window runs", countPrompts(s, plain) == 3, "3 turns", fmt.Sprint(countPrompts(s, plain)))
	checkDuplicateFailureAndImage(s, work.ID)
}

func checkDuplicateFailureAndImage(s *scenario, chat string) {
	s.T.Helper()
	count := func() int { return len(promptConfirmations(s, chat, "Duplicate request ignored")) }
	before := count()
	failed := s.Token("failed")
	testOK(s.T, s.Model.Enqueue(fakemodel.Reply{Status: 400, Error: "fixture rejected this request"}))
	post(s, chat, "This one fails first "+failed)
	awaitMessage(s, chat, "fixture rejected this request")
	answerPrompt(s, chat, "This one fails first "+failed, failed)
	s.Check("resending a failed prompt runs within the window", countPrompts(s, failed) == 2 && count() == before, "2 turns, no new duplicate notice", lastSUT(s, chat))
	token := s.Token("image")
	for i, image := range [][]byte{tinyPNG(), append(tinyPNG(), 0)} {
		answer := fmt.Sprintf("Image %d %s", i, token)
		enqueue(s, fakemodel.Text(answer))
		_, err := s.Graph.PostImageAsUser(chat, "Same image caption "+token, image)
		testOK(s.T, err)
		awaitMessage(s, chat, answer)
	}
	s.Check("a different image with the same caption runs", countPrompts(s, token) == 2 && count() == before, "2 image turns, no new duplicate notice", lastSUT(s, chat))
}
