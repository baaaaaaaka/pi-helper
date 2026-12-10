package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

// cxp turns/silence_test.go
func TestSilenceHintsAndNoStallKill(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "SILENCE", harness.Options{
		Guarantees: []string{"R-19", "R-20", "R-22", "F-TRN-18"},
		Title:      "a silent Codex turn: notices at 2 min then every 5 min, cancel guidance from 7 min and stuck wording from 15 min (first due around 17 min); never stopped by the helper",
		Budget:     90 * time.Second,
		NoStart:    true,
		Seam: harness.Seam{ManualSilenceClock: true, Knobs: map[string]string{
			"SilenceHint": "2s", "SilenceRepeat": "5s", "SilenceCancelHint": "7s", "SilenceStuck": "15s",
		}},
	})
	clockPath := filepath.Join(s.Env.Home, testseam.SilenceClockFile)
	testOK(t, os.WriteFile(clockPath, nil, 0o600))
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	epoch := time.Unix(1_700_000_000, 0)
	const modelPause = 27 * time.Second
	advance := func(elapsed time.Duration) {
		at := epoch.Add(elapsed)
		testOK(t, os.Chtimes(clockPath, at, at))
		if elapsed >= modelPause {
			gate.Release()
		}
	}
	advance(0)
	s.StartSUT()
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "silence")
	token := s.Token("silent")
	enqueue(s, gate, fakemodel.Text(answerFor(token)))
	post(s, work.ID, "A task that goes silent "+token)
	checkModelPrompt(s, 1, token)
	awaitBarrier(s, gate)
	s.Require("the helper handled the initial input before advancing the clock", commandLimit, func() (bool, string) {
		_, err := os.Stat(filepath.Join(s.Env.Home, testseam.SilenceInputFile))
		return err == nil, fmt.Sprint(err)
	})
	stepSilenceClock(s, work.ID, advance)
	assertSilenceNotices(s, work.ID)
	s.Check("the stream is still active after silence notices", s.Model.InFlight() == 1, "1 active stream", fmt.Sprint(s.Model.InFlight()))

	expectCommand(s, work.ID, "helper cancel running", "cancel requested for running turn")
	awaitMessage(s, work.ID, "Pi request canceled.")
	s.Require("cancel reaches the fake model connection", commandLimit, func() (bool, string) {
		return s.Model.InFlight() == 0, fmt.Sprintf("%d streams active", s.Model.InFlight())
	})
	advance(modelPause)
	next := s.Token("next")
	answerPrompt(s, work.ID, "Next prompt "+next, next)
	awaitMessage(s, control.ID, next)
	s.Check("cancelled turn has no final", len(answerPosts(s, work.ID, token)) == 0, "0 answers", fmt.Sprint(answerPosts(s, work.ID, token)))
	assertSilenceNotices(s, work.ID)
}

const stillWorking = "Still working. No new Pi update yet"
const stuckNotice = "It may be stuck"

func stepSilenceClock(s *scenario, chat string, advance func(time.Duration)) {
	s.T.Helper()
	// Hold each clock reading until Graph observes the corresponding send.
	// Advancing by a single jump would skip the intermediate repeat times.
	for i, due := range []int{2, 7, 12, 17, 22} {
		advance(time.Duration(due) * time.Second)
		s.Require(fmt.Sprintf("silence notice %d at virtual second %d", i+1, due), commandLimit, func() (bool, string) {
			n := len(s.SUTMessagesContaining(chat, stillWorking)) + len(s.SUTMessagesContaining(chat, stuckNotice))
			return n >= i+1, fmt.Sprintf("%d notices", n)
		})
	}
}

func assertSilenceNotices(s *scenario, chat string) {
	s.T.Helper()
	const cancel = "This is taking longer than usual"
	const stuckHelp = "I will not retry automatically. To stop the running request, send helper cancel running"
	var text []string
	for _, m := range s.SUTMessages(chat) {
		plain := harness.NormalizeSpace(m.PlainText())
		if strings.Contains(plain, stillWorking) || strings.Contains(plain, stuckNotice) {
			text = append(text, plain)
		}
	}
	stillCount := len(s.SUTMessagesContaining(chat, stillWorking))
	stuckCount := len(s.SUTMessagesContaining(chat, stuckNotice))
	stuckAdvice := len(s.SUTMessagesContaining(chat, stuckHelp))
	ordered := len(text) == 5 && !strings.Contains(text[0], cancel) && strings.Contains(text[1], cancel) && strings.Contains(text[2], cancel)
	s.Check("silence notices progress from brief status to guidance to stuck", ordered && stillCount == 3 && stuckCount == 2 && stuckAdvice == 2,
		"3 notices and 2 stuck messages with cancellation guidance", fmt.Sprint(text))
}
