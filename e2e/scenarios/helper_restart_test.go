package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp lifecycle/helper_restart_test.go
func TestHelperRestartConfirmation(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "lifecycle", "RESTART", harness.Options{
		Guarantees: []string{"helper-restart-one-confirmation"},
		Title:      "`helper restart now`: one confirmation, posted by the new process after it owns the scope",
		Budget:     120 * time.Second,
	})
	control := readyControlChat(s)
	chat, _ := newWorkChat(s, control, "restart")
	warm := s.Token("warm")
	answerPrompt(s, chat.ID, "First task "+warm, warm)
	awaitMessage(s, control.ID, warm)

	oldInst := s.SUT.Instance()
	cmdSeq := s.Graph.LastSeq()
	post(s, control.ID, "helper restart now")
	confirmations := func() []fakegraph.Message {
		var out []fakegraph.Message
		for _, m := range s.SUTMessages(control.ID) {
			if m.RequestSeq > cmdSeq && m.Instance != "" && m.Instance != oldInst && strings.Contains(m.PlainText(), "Helper restart completed") {
				out = append(out, m)
			}
		}
		return out
	}
	s.WaitFor("a restart confirmation from a new instance", 60*time.Second, func() (bool, string) {
		return len(confirmations()) > 0, "instance " + s.SUT.Instance()
	})
	pollAfter(s, control.ID)
	conf := confirmations()

	var replies []string
	for _, m := range s.SUTMessages(control.ID) {
		if m.RequestSeq > cmdSeq {
			replies = append(replies, fmt.Sprintf("[%s] %s", m.Instance, clip(harness.NormalizeSpace(m.PlainText()), 110)))
		}
	}
	newInst := s.SUT.Instance()
	s.Check("restart: a new helper process takes over", newInst != oldInst && s.SUT.Running(), "a new running instance", fmt.Sprintf("old=%s now=%s running=%v", oldInst, newInst, s.SUT.Running()), replies...)
	s.Check("restart: exactly one confirmation, from the new process", len(conf) == 1, "1", fmt.Sprint(len(conf)), replies...)
	if len(conf) > 0 {
		c := conf[0]
		var firstNew int64
		if rs := s.Graph.Requests(fakegraph.RequestFilter{Instance: c.Instance, Since: cmdSeq}); len(rs) > 0 {
			firstNew = rs[0].Seq
		}
		oldAfter := len(s.Graph.Requests(fakegraph.RequestFilter{Instance: oldInst, Since: c.RequestSeq}))
		s.Check("restart: the confirmation follows the new process's takeover; the old one is gone", firstNew > 0 && firstNew < c.RequestSeq && oldAfter == 0,
			"new instance active before the confirmation, 0 old-instance requests after it", fmt.Sprintf("first new request #%d, confirmation #%d, old-instance requests after it %d", firstNew, c.RequestSeq, oldAfter))
	}
	next := s.Token("after")
	answerPrompt(s, chat.ID, "After the restart "+next, next)
	awaitMessage(s, control.ID, next)
	modelCount(s, 2)
	s.Check("restart: work continues afterwards", len(s.SUTMessagesContaining(chat.ID, "answer for "+next)) == 1, "answered once", fmt.Sprint(countPrompts(s, next)), s.Transcript(chat.ID, 8)...)
}
