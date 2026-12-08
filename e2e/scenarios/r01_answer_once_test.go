package scenarios

import (
	"fmt"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp turns/r01_answer_once_test.go (R-1, R-2, R-3).
func TestR01_R02_R03_AnswerExactlyOnce(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "R-1-2-3", harness.Options{
		Guarantees: []string{"R-1", "R-2", "R-3", "F-CTL-1", "F-CTL-4", "UX:A2", "UX:A3", "UX:C6", "UX:H5", "UX:附录A/消息"},
		Title:      "one prompt -> one Codex call -> one final answer; control chat basics",
	})
	control := readyControlChat(s)
	controlChats := 0
	for _, c := range s.Graph.Chats() {
		if strings.Contains(c.Topic, harness.ControlChatTopicMarker) {
			controlChats++
		}
	}
	work, _ := newWorkChat(s, control, "r01")
	chatsAfterNew := len(s.Graph.Chats())

	token := s.Token("msg")
	answer := answerFor(token)
	enqueue(s, fakemodel.Text(answer))
	prompt := post(s, work.ID, "Please reply to "+token)
	req := modelRequest(s, 1)
	s.Check("Pi received the Teams prompt", strings.Contains(modelPrompt(s, req), token), token, modelPrompt(s, req))
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, control.ID, "Request: Please reply to "+token)
	modelCount(s, 1)

	finals := s.SUTMessagesContaining(work.ID, answer)
	transcript := s.Transcript(work.ID, 30)
	s.Check("R-1/R-2 final answer appears exactly once", len(finals) == 1, "1 message containing the answer", fmt.Sprint(len(finals)), transcript...)
	const footer = "<hr/><p><strong>🔧 Helper:</strong> model - fake/probe</p>"
	s.Check("H5 final has the separator and the model that answered", len(finals) == 1 &&
		strings.Contains(strings.ReplaceAll(finals[0].Content, "\n", ""), footer), footer, strings.Join(transcript, "\n"))
	confirmations := promptConfirmations(s, work.ID, "Request accepted")
	s.Check("R-2 exactly one ACK", len(confirmations) == 1, "1 ACK", fmt.Sprintf("%d ACKs", len(confirmations)), transcript...)
	s.Check("the ACK is appended to the original prompt", len(confirmations) == 1 && confirmations[0].ID == prompt.ID &&
		len(s.SUTMessagesContaining(work.ID, "Request accepted")) == 0, "one edited owner prompt, zero ACK posts", fmt.Sprintf("%+v", confirmations))
	s.Check("F-CTL-4 `new` creates exactly one work chat", chatsAfterNew == 2, "2 chats (control + work)", fmt.Sprintf("%d chats", chatsAfterNew))
	s.Check("F-CTL-1 one control chat", controlChats == 1, "1", fmt.Sprint(controlChats))
	posts := s.Graph.Requests(fakegraph.RequestFilter{Route: "POST /chats/{chat}/messages", ChatID: work.ID})
	s.Note("work chat POSTs: %d; requests: %v", len(posts), s.RequestsSummary(fakegraph.RequestFilter{}))
}
