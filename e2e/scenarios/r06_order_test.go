package scenarios

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp turns/r06_order_test.go (R-6, R-30, R-3).
func TestR06_AnswersInOrder(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "R-6", harness.Options{
		Guarantees: []string{"R-6", "R-30", "R-3", "UX:附录A/Teams 交互"},
		Title:      "three prompts in one chat are executed FIFO and answered in order",
		Budget:     90 * time.Second,
		Golden:     harness.GoldenOptions{Masks: []harness.Mask{queueReceiptMask()}},
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r06")
	tokens := [3]string{s.Token("first"), s.Token("second"), s.Token("third")}
	gates := [3]*fakemodel.Barrier{fakemodel.NewBarrier(), fakemodel.NewBarrier(), fakemodel.NewBarrier()}
	for i, gate := range gates {
		defer gate.Release()
		enqueue(s, gate, fakemodel.Text(answerFor(tokens[i])))
	}
	for i, token := range tokens {
		post(s, work.ID, fmt.Sprintf("helper queue Step %d: %s", i+1, token))
		if i == 0 {
			awaitBarrier(s, gates[0])
		}
	}
	s.Require("the other two prompts are queued", commandLimit, func() (bool, string) {
		n := len(promptConfirmations(s, work.ID, "Queued."))
		return n == 2, fmt.Sprintf("%d queued receipts", n)
	})
	s.Check("R-30 only the first model stream started", len(s.Model.RequestTimes()) == 1, "1 call", fmt.Sprint(len(s.Model.RequestTimes())))
	for i, gate := range gates {
		awaitBarrier(s, gate)
		prompt := modelPrompt(s, modelRequest(s, i+1))
		s.Check("R-30 Pi executes prompts FIFO", strings.Contains(prompt, tokens[i]), tokens[i], clip(prompt, 160))
		s.Check("R-30 at most one running turn per session", s.Model.InFlight() == 1, "one active stream", fmt.Sprint(s.Model.InFlight()))
		gate.Release()
		awaitMessage(s, work.ID, answerFor(tokens[i]))
		awaitMessage(s, control.ID, tokens[i])
	}
	assertAnswerOrder(s, work.ID, tokens[:])
	modelCount(s, len(tokens))
}

func queueReceiptMask() harness.Mask {
	const prefix = "   | <p>helper queue Step 2: E2E-R6-second-2</p>\n   | <hr/>\n   | <p><strong>🔧 Helper:</strong></p>\n"
	const before = "   | <p>⏳ <strong>Queued.</strong> Your request will run when the current work in this chat finishes, behind 1 other queued request.</p>\n   | <p>To cancel it: <code>helper cancel</code> (cancels the newest queued request).</p>\n"
	const after = "   | <p>⏳ <strong>Queued.</strong> Your request will run after the current one finishes.</p>\n   | <p><strong>Running now:</strong> Step 1: E2E-R6-first-1</p>\n   | <p>To cancel it: <code>helper cancel</code> (cancels the newest queued request). To interrupt the running one: <code>helper cancel running</code>.</p>\n"
	return harness.Mask{
		Pattern: regexp.MustCompile(regexp.QuoteMeta(prefix) + "(?:" + regexp.QuoteMeta(before) + "|" + regexp.QuoteMeta(after) + ")"),
		Replace: prefix + "   | <queue status depends on when the first turn starts>\n",
		Reason:  "the frozen scenario allows either queue status before starting its first turn",
	}
}

func assertAnswerOrder(s *scenario, chat string, tokens []string) {
	s.T.Helper()
	var got []string
	for _, message := range s.SUTMessages(chat) {
		for _, token := range tokens {
			if strings.Contains(message.PlainText(), answerFor(token)) {
				got = append(got, token)
			}
		}
	}
	s.Check("R-6 answers appear once each in prompt order", strings.Join(got, " ") == strings.Join(tokens, " "),
		strings.Join(tokens, " "), strings.Join(got, " "), s.Transcript(chat, 30)...)
}
