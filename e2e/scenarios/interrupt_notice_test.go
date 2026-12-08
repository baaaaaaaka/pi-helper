package scenarios

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp crash/interrupt_notice_test.go
func TestInterruptionNoticeText(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "crash", "INT-NOTICE", harness.Options{
		Guarantees: []string{"R-33", "B-5", "interrupt-notice-once-no-internal-ids"},
		Title:      "interruption notice: one per interrupted turn, at restart, before the next turn, without internal ids",
		Budget:     150 * time.Second,
		Golden:     harness.GoldenOptions{FinishedNotices: "several chats finish together after the restart"},
	})
	modelCount(s, 6)
	control := readyControlChat(s)
	a, _ := newWorkChat(s, control, "int-a")
	b, _ := newWorkChat(s, control, "int-b")
	c, _ := newWorkChat(s, control, "int-c")
	running := [...]string{s.Token("runa"), s.Token("runb")}
	quick := s.Token("idlec")
	answerPrompt(s, c.ID, "Quick task "+quick, quick)
	awaitMessage(s, control.ID, quick)
	for i, work := range [...]string{a.ID, b.ID} {
		token := running[i]
		gate := fakemodel.NewBarrier()
		defer gate.Release()
		enqueue(s, gate)
		post(s, work, "Long task "+token)
		awaitBarrier(s, gate)
		checkModelPrompt(s, i+2, token)
	}

	since := s.Graph.LastSeq()
	s.CrashSUT()
	s.StartSUT()
	for _, chat := range [...]string{a.ID, b.ID} {
		text := awaitReply(s, chat, "Pi request interrupted")
		checkInterruptPrivacy(s, text, []string{a.ID, b.ID, c.ID})
	}
	for i, chat := range [...]string{a.ID, b.ID, c.ID} {
		token := s.Token([...]string{"nexta", "nextb", "nextc"}[i])
		answerPrompt(s, chat, "Next request "+token, token)
		pollAfter(s, chat)
		assertInterruptBeforeFinal(s, chat, since, token, [...]int{1, 1, 0}[i])
	}
}

func checkInterruptPrivacy(s *scenario, text string, ids []string) {
	for _, private := range []string{s.Env.Home, s.Env.StateDir, "turn:inbound", "19:", "/chats/"} {
		s.Check("interruption omits "+private, !strings.Contains(text, private), "no private state", text)
	}
	for _, id := range ids {
		for _, private := range []string{id, base64.RawURLEncoding.EncodeToString([]byte(id))} {
			s.Check("interruption omits chat identifier", !strings.Contains(text, private), "no chat identifiers", text)
		}
	}
}

func assertInterruptBeforeFinal(s *scenario, chat string, since int64, token string, want int) {
	finals := s.SUTMessagesContaining(chat, answerFor(token))
	notices := s.SUTMessagesContaining(chat, "Pi request interrupted")
	s.Check("one final after the restart", len(finals) == 1, "one answer", fmt.Sprint(finals))
	s.Check("restart interruption notice count for "+chat, len(notices) == want, fmt.Sprint(want), fmt.Sprint(notices))
	for _, notice := range notices {
		s.Check("interruption posted after restart and before the next answer",
			since < notice.RequestSeq && len(finals) == 1 && notice.RequestSeq < finals[0].RequestSeq,
			"restart then notice then next answer", fmt.Sprint(s.Transcript(chat, 10)))
	}
}
