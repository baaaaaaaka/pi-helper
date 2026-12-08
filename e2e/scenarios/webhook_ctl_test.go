package scenarios

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/webhook_test.go
func TestWebhookFromControlChat(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "WEBHOOK-CTL", harness.Options{
		Guarantees: []string{"F-CTL-14"},
		Title:      "`helper webhook setup|<url>|test|status|off` in the control chat with v0.1.20's texts, one test card per command",
		Budget:     200 * time.Second,
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	expectCommand(s, control.ID, "helper webhook", "Workflow webhook", "helper webhook setup", "helper webhook test", "not echoed back.")
	expectCommand(s, control.ID, "helper webhook setup", "Workflow webhook setup", "Send webhook alerts to a chat", "Chat ID: "+control.ID)
	expectCommand(s, control.ID, "helper webhook status", "Workflow webhook disabled.")
	expectCommand(s, control.ID, "helper webhook test", "Workflow webhook test failed.", "Teams workflow notifications are disabled")

	hook := s.Graph.NewWorkflowWebhook()
	expectCommand(s, control.ID, "helper webhook "+strings.Replace(hook, "https://", "http://", 1), "Workflow webhook URL was not saved.")
	s.Check("nothing was posted while the webhook was off", len(s.Graph.WorkflowCards()) == 0, "0 cards", fmt.Sprint(len(s.Graph.WorkflowCards())))
	expectCommand(s, control.ID, "helper webhook "+hook, "Workflow webhook enabled.", "private secret file", "helper webhook test")
	expectCommand(s, control.ID, "helper webhook status", "Workflow webhook enabled.", "Webhook URL: configured as a local private secret file.")
	out, code := s.RunCLI(commandLimit, "teams", "workflow", "status")
	s.Check("CLI status shows the chat's setting", code == 0 && strings.Contains(out, "Teams workflow notifications: enabled") &&
		strings.Contains(out, "Webhook URL file: configured"), "enabled, file configured", out)

	expectCommand(s, control.ID, "helper webhook test", "Workflow webhook test card queued.")
	checkTestCards(s, control.ID, 1)
	work, _ := newWorkChat(s, control, "hook")
	before := len(s.Graph.AcceptedWorkflowCards())
	token := s.Token("final")
	answerPrompt(s, work.ID, "Short question "+token, token)
	s.Require("a final after enabling sends a card without restart", commandLimit, func() (bool, string) {
		n := len(s.Graph.AcceptedWorkflowCards())
		return n == before+1, fmt.Sprintf("%d cards", n)
	})
	waitOutboxSettled(s, entryStore(s))
	checkWebhookAcrossRestart(s, control.ID, hook)
}

func checkTestCards(s *scenario, control string, count int) {
	s.T.Helper()
	s.Require("one card per test command opens the Control chat", commandLimit, func() (bool, string) {
		n := 0
		for _, c := range s.Graph.AcceptedWorkflowCards() {
			if !strings.Contains(strings.Join(c.Texts, "\n"), "Pi helper notification test") {
				continue
			}
			for _, action := range c.Actions {
				link, _ := action["url"].(string)
				if decoded, err := url.PathUnescape(link); err == nil && strings.Contains(decoded, control) {
					n++
				}
			}
		}
		return n == count, fmt.Sprintf("%d cards link to Control", n)
	})
}

func checkWebhookAcrossRestart(s *scenario, control, hook string) {
	s.T.Helper()
	s.StopSUT()
	post(s, control, "helper webhook test")
	s.StartSUT()
	checkTestCards(s, control, 2)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	s.StartSUT()
	pollAfter(s, control)
	replies := len(s.SUTMessagesContaining(control, "Workflow webhook test card queued."))
	s.Check("the queued test posts one reply across two restarts", replies == 2, "2 replies", fmt.Sprint(replies))
	expectCommand(s, control, "helper webhook off", "Workflow webhook disabled.")
	expectCommand(s, control, "helper webhook status", "Workflow webhook disabled.")
	n := len(s.Graph.WorkflowCards())
	expectCommand(s, control, "helper webhook test", "Workflow webhook test failed.", "Teams workflow notifications are disabled")
	s.Check("no card after disabling the webhook", len(s.Graph.WorkflowCards()) == n, fmt.Sprint(n), fmt.Sprint(len(s.Graph.WorkflowCards())))
	for _, chat := range s.Graph.Chats() {
		for _, m := range s.SUTMessages(chat.ID) {
			if strings.Contains(m.PlainText(), hook) || strings.Contains(m.PlainText(), fakegraph.WorkflowHost) {
				s.T.Errorf("the helper echoed the webhook in Teams message %s", m.ID)
			}
		}
	}
}
