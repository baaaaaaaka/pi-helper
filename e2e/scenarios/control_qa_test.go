package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/control_qa_test.go
func TestControlQuestion(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CTL-QA", harness.Options{
		Guarantees: []string{"F-CTL-10", "UX:G3"},
		Title:      "a control-chat question is acknowledged and answered by Codex in the control chat, once",
		Budget:     150 * time.Second,
	})
	modelCount(s, 3)
	slow := s.Token("slow")
	control := readyControlChat(s)
	chats := len(s.Graph.Chats())
	checkControlQuestionContext(s, control.ID)

	expectCommand(s, control.ID, "ask", "usage: ask <question>")
	s.Check("bare ask runs nothing", len(s.Model.RequestTimes()) == 2, "two prior requests only", fmt.Sprint(len(s.Model.RequestTimes())))
	checkControlQuestionCancel(s, control.ID, slow)
	pollAfter(s, control.ID)
	s.Check("a control answer gets no separate finished notice", countIn(s, control.ID, "The answer is ready in the work chat") == 0,
		"0 notices", fmt.Sprint(s.Transcript(control.ID, 4)))
	s.Check("the control session is not mirrored", len(s.Graph.Chats()) == chats, fmt.Sprint(chats), fmt.Sprint(len(s.Graph.Chats())))
}

func checkControlQuestionContext(s *scenario, chat string) {
	q1 := s.Token("ask")
	first := "what does " + q1 + " mean?"
	answerPrompt(s, chat, "ask "+first, q1)
	prompt := modelPrompt(s, modelRequest(s, 1))
	s.Check("ask uses the control envelope and removes the command prefix",
		strings.HasPrefix(prompt, "[codex-helper-control]\n<codex-helper-control-context version=\"1\">") &&
			strings.HasSuffix(prompt, "User message:\n"+first) && strings.Contains(prompt, "Current helper state:"),
		"control envelope and the first question last", clip(prompt, 300))
	var acks int
	for _, ack := range promptConfirmations(s, chat, controlQuestionAck) {
		if strings.Contains(ack.PlainText(), "helper cancel turn-") {
			acks++
		}
	}
	s.Check("one control ACK names its turn", acks == 1, "1", fmt.Sprint(acks))
	matches := s.SUTMessagesContaining(chat, answerFor(q1))
	s.Check("the answer mentions the owner", len(matches) == 1 && len(matches[0].Mentions) == 1, "one answer with an @mention", s.OutputTail(300))

	q2 := s.Token("plain")
	answerPrompt(s, chat, "How do I start project work? "+q2, q2)
	next := modelPrompt(s, modelRequest(s, 2))
	s.Check("the control session supplies its recent chat history",
		strings.Contains(next, "- recent_control_chat_history:") && strings.Contains(next, first) && strings.Contains(next, "control-chat-history.txt"),
		"previous question and control history path", clip(next, 300))
	checkModelProfile(s, 2, "probe", "low")
}

func checkControlQuestionCancel(s *scenario, chat, slow string) {
	block := fakemodel.NewBarrier()
	enqueue(s, block)
	post(s, chat, "please think about "+slow)
	awaitBarrier(s, block)
	checkModelPrompt(s, 3, slow)
	expectCommand(s, chat, "helper cancel running", "cancel requested for running turn", "please think about "+slow)
	s.Require("the cancelled model stream ends", commandLimit, func() (bool, string) {
		return s.Model.InFlight() == 0, "model stream still active"
	})
	expectCommand(s, chat, "helper cancel last", "no running or queued turn")
}
