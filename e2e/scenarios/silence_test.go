package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp turns/silence_test.go
func TestSilenceHintsAndNoStallKill(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "SILENCE", harness.Options{
		Guarantees: []string{"R-19", "R-20", "R-22", "F-TRN-18"},
		Title:      "a silent Codex turn: notices at 2 min then every 5 min, cancel guidance from 7 min and stuck wording from 15 min (first due around 17 min); never stopped by the helper",
		Budget:     90 * time.Second,
		Seam: harness.Seam{Knobs: map[string]string{
			"SilenceHint": "2s", "SilenceRepeat": "5s", "SilenceCancelHint": "7s", "SilenceStuck": "15s",
		}},
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "silence")
	token := s.Token("silent")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text(answerFor(token)))
	post(s, work.ID, "A task that goes silent "+token)
	checkModelPrompt(s, 1, token)
	awaitBarrier(s, gate)
	assertSilenceNotices(s, work.ID)
	s.Check("the stream is still active after silence notices", s.Model.InFlight() == 1, "1 active stream", fmt.Sprint(s.Model.InFlight()))

	expectCommand(s, work.ID, "helper cancel running", "cancel requested for running turn")
	awaitMessage(s, work.ID, "Pi request canceled.")
	s.Require("cancel reaches the fake model connection", commandLimit, func() (bool, string) {
		return s.Model.InFlight() == 0, fmt.Sprintf("%d streams active", s.Model.InFlight())
	})
	gate.Release()
	next := s.Token("next")
	answerPrompt(s, work.ID, "Next prompt "+next, next)
	awaitMessage(s, control.ID, next)
	s.Check("cancelled turn has no final", len(answerPosts(s, work.ID, token)) == 0, "0 answers", fmt.Sprint(answerPosts(s, work.ID, token)))
	assertSilenceNotices(s, work.ID)
}

func assertSilenceNotices(s *scenario, chat string) {
	s.T.Helper()
	const still = "Still working. No new Pi update yet"
	const cancel = "This is taking longer than usual"
	const stuck = "It may be stuck"
	const stuckHelp = "I will not retry automatically. To stop the running request, send helper cancel running"
	s.Require("the second stuck notice is visible", commandLimit, func() (bool, string) {
		n := len(s.SUTMessagesContaining(chat, stuck))
		return n >= 2, fmt.Sprintf("%d stuck notices", n)
	})
	var text []string
	for _, m := range s.SUTMessages(chat) {
		plain := harness.NormalizeSpace(m.PlainText())
		if strings.Contains(plain, still) || strings.Contains(plain, stuck) {
			text = append(text, plain)
		}
	}
	stillCount := len(s.SUTMessagesContaining(chat, still))
	stuckCount := len(s.SUTMessagesContaining(chat, stuck))
	stuckAdvice := len(s.SUTMessagesContaining(chat, stuckHelp))
	ordered := len(text) == 5 && !strings.Contains(text[0], cancel) && strings.Contains(text[1], cancel) && strings.Contains(text[2], cancel)
	s.Check("silence notices progress from brief status to guidance to stuck", ordered && stillCount == 3 && stuckCount == 2 && stuckAdvice == 2,
		"3 notices and 2 stuck messages with cancellation guidance", fmt.Sprint(text))
}
