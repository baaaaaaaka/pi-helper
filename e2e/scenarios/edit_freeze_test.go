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

// cxp edits/edits_test.go
func TestFreezeNotice(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-FREEZE", harness.Options{
		Guarantees: []string{"F-WRK-5", "R-22"},
		Title:      "an auto-parked chat's newest message is edited once to carry the freeze notice; a prompt sent while parked runs after the wake",
		Budget:     150 * time.Second,
		Seam:       harness.Seam{Knobs: map[string]string{"ParkAfter": "5s"}},
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "freeze")
	tok := askWork(s, control.ID, work.ID, "first")
	id := sessionID(s, work.ID)
	final := answerMessage(s, work.ID, tok)
	fe, frozen := waitEdited(s, work.ID, final.ID, "This chat is paused", 45*time.Second)
	text := harness.NormalizeSpace(fe.PlainText())
	s.Check("the parked chat's newest message (the answer) carries the freeze notice", frozen &&
		strings.Contains(text, tok) && strings.Contains(text, "Messages sent here while it is paused are read and run once it wakes.") &&
		strings.Contains(text, "Send: r "+id), "answer + notice with `r "+id+"`", clip(text, 400))

	held := s.Token("held")
	post(s, work.ID, "Typed while parked "+held)
	pollAfter(s, control.ID)
	ranEarly := countPrompts(s, held)
	enqueue(s, fakemodel.Text(answerFor(held)))
	if _, ok := command(s, control.ID, "r "+id, "Resumed "+id); !ok {
		return
	}
	_, heldAnswered := s.WaitSUTMessage(work.ID, answerFor(held), commandLimit)
	s.Check("a prompt sent while parked runs once, after the wake", ranEarly == 0 && heldAnswered && countPrompts(s, held) == 1,
		"0 turns while parked, 1 after", fmt.Sprintf("before wake %d, answered=%v, turns %d", ranEarly, heldAnswered, countPrompts(s, held)))
	second := answerMessage(s, work.ID, held)
	_, refrozen := waitEdited(s, work.ID, second.ID, "This chat is paused", 45*time.Second)
	pollAfter(s, control.ID)
	notices, posted := 0, 0
	for _, m := range s.SUTMessages(work.ID) {
		if strings.Contains(m.PlainText(), "This chat is paused") {
			notices++
			if m.PatchCount == 0 {
				posted++
			}
		}
	}
	first, _ := message(s, work.ID, final.ID)
	s.Check("each park adds its notice once, by an edit", refrozen && notices == 2 && posted == 0 && first.PatchCount == 1,
		"2 notices (one per park), both edits, the first answer edited once",
		fmt.Sprintf("second=%v notices=%d posted=%d first edits=%d", refrozen, notices, posted, first.PatchCount))
}

func waitEdited(s *scenario, chat, id, sub string, timeout time.Duration) (fakegraph.Message, bool) {
	var got fakegraph.Message
	ok := s.Poll(timeout, func() bool {
		m, found := message(s, chat, id)
		got = m
		return found && strings.Contains(harness.NormalizeSpace(m.PlainText()), harness.NormalizeSpace(sub))
	})
	return got, ok
}

func message(s *scenario, chat, id string) (fakegraph.Message, bool) {
	for _, m := range s.Graph.Messages(chat) {
		if m.ID == id {
			return m, true
		}
	}
	return fakegraph.Message{}, false
}
