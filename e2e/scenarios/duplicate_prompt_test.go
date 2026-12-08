package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp chats/duplicate_prompt_test.go
func TestDuplicatePromptIgnoredThenRetried(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "DUP", harness.Options{
		Guarantees: []string{"F-WRK-dup", "R-3", "R-22", "UX:附录A/输入"},
		Title:      "same prompt twice within 3 min: one run + one notice; `helper retry` forces a rerun",
		Budget:     90 * time.Second,
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "dup")
	tok := s.Token("same")
	text := "Run the nightly check " + tok
	enqueue(s, fakemodel.Text(answerFor(tok)))
	post(s, work.ID, text)
	awaitMessage(s, work.ID, answerFor(tok))
	awaitMessage(s, control.ID, tok)
	post(s, work.ID, text)
	noticed := waitPromptConfirmation(s, work.ID, "Duplicate request ignored", 20*time.Second)
	callsBefore := len(s.Model.RequestTimes())
	notices := len(promptConfirmations(s, work.ID, "Duplicate request ignored"))

	retrySeq := s.Graph.LastSeq()
	retryAnswer := strings.Replace(answerFor(tok), "E2EANSWER-1", "E2EANSWER-2", 1)
	enqueue(s, fakemodel.Text(retryAnswer))
	post(s, work.ID, "helper retry")
	retried := s.Poll(25*time.Second, func() bool { return len(s.Model.RequestTimes()) >= 2 })
	if retried {
		awaitMessage(s, work.ID, retryAnswer)
	}
	modelCount(s, 2)
	var replies []string
	for _, m := range s.SUTMessages(work.ID) {
		if m.RequestSeq > retrySeq {
			replies = append(replies, clip(harness.NormalizeSpace(m.PlainText()), 160))
		}
	}

	tr := s.Transcript(work.ID, 15)
	s.Check("R-3 duplicate within 3 min does not run Codex again", callsBefore == 1, "1 call", fmt.Sprint(callsBefore), tr...)
	s.Check("duplicate gets exactly one 'duplicate ignored' notice", noticed && notices == 1, "1 notice", fmt.Sprint(notices))
	s.Check("`helper retry` forces the ignored duplicate to run", retried && len(s.Model.RequestTimes()) == 2, "a second Pi call",
		fmt.Sprintf("%d calls; helper replies: %q", len(s.Model.RequestTimes()), replies))
	if !retried {
		usage := false
		for _, r := range replies {
			usage = usage || strings.Contains(strings.ToLower(r), "usage") || strings.Contains(strings.ToLower(r), "retry")
		}
		s.Note("helper retry did not rerun; reply mentions retry/usage: %v", usage)
	}
}
