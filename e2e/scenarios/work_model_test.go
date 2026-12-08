package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/model_cmds_test.go
func TestWorkModelCommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-MODEL", harness.Options{
		Guarantees: []string{"cmd-model", "F-TRN-7", "UX:C1", "UX:C2", "UX:R2"},
		Title:      "`model status|list|switch|use|reset|fork` in a Work chat, with v0.1.20's texts",
		Budget:     240 * time.Second,
	})
	modelCount(s, 4)
	control := readyControlChat(s)
	work, dir := newWorkChat(s, control, "model")
	expectCommand(s, work.ID, "model", "Chat: Work", "fake/probe", "Selection: global default", "Effective effort: medium", "Switchable: yes.")
	expectCommand(s, work.ID, "models", "Verified models", "Current chat model (Work)", "fake/probe", "fake/quick")
	expectCommand(s, work.ID, "helper model what models are available?", "Verified models")
	first := askWork(s, control.ID, work.ID, "default")
	checkModelProfile(s, 1, "probe", "medium")
	id := sessionID(s, work.ID)

	expectCommand(s, work.ID, "helper model switch fake/quick", "Model profile switched for this Work chat",
		"fake/quick", "low", "Selection: chat override", "These settings apply when this chat next starts work.")
	askWork(s, control.ID, work.ID, "mini")
	checkModelProfile(s, 2, "quick", "low")
	request := modelRequest(s, 2)
	s.Check("switch preserves the prior prompt in the model context", strings.Contains(request.Body, first), first, clip(request.Body, 500))
	s.Check("the same chat retains its session", id != "" && sessionID(s, work.ID) == id, id, sessionID(s, work.ID))
	checkModelChanges(s, work.ID)
	askWork(s, control.ID, work.ID, "reset")
	checkModelProfile(s, 3, "probe", "medium")
	checkModelFork(s, control.ID, work.ID, dir, id)
}

func checkModelChanges(s *scenario, chat string) {
	s.T.Helper()
	expectCommand(s, chat, "helper model use quick", "Model profile already selected", "fake/quick")
	expectCommand(s, chat, "helper effort set high", "is not supported by model", "fake/quick", "available values:")
	expectCommand(s, chat, "helper model switch fake/probe", "Model profile switched for this Work chat")
	expectCommand(s, chat, "helper effort high", "Reasoning effort updated for this Work chat", "Effective for next turn: high")
	expectCommand(s, chat, "helper model switch fake/quick", "Model profile switched", "fake/quick",
		"Your explicit reasoning effort high is not supported by the target model; it was reset to low.")
	expectCommand(s, chat, "helper model switch no-such-model", "Unknown model")
	expectCommand(s, chat, "helper model no-such-model", "Work chat model commands:", "model fork <name>")
	expectCommand(s, chat, "helper model switch", "usage: model use <model> [effort]")
	expectCommand(s, chat, "helper model provider", "Unknown model command", "provider")
	expectCommand(s, chat, "helper model reset", "Model profile switched for this Work chat", "Selection: global default")
}

func checkModelFork(s *scenario, control, work, dir, originalID string) {
	s.T.Helper()
	known := knownChats(s)
	seq := s.Graph.LastSeq()
	post(s, work, "helper model fork fake/quick")
	fork := waitNewWorkChat(s, known, "fork chat created")
	if link, ok := replyAfter(s, work, seq, "Forked Work chat", commandLimit); !ok || !strings.Contains(link, "fake/quick") {
		s.T.Errorf("model fork reply lacks the selected model: %s", link)
	}
	ready, ok := s.WaitSUTMessage(fork.ID, "Work chat is ready", commandLimit)
	id := sessionID(s, fork.ID)
	s.Check("fork uses the same directory, a new session, and the selected model",
		ok && strings.Contains(harness.NormalizeSpace(ready.PlainText()), dir) && strings.Contains(ready.PlainText(), "fake/quick") && id != "" && id != originalID,
		"same directory, new session, fake/quick", fmt.Sprintf("session %q: %s", id, ready.PlainText()))
	// A fork can finish its first read before posting the ready anchor.
	// Once idle, it relies on activity scans for new messages.
	if _, ok := s.WaitPolled(fork.ID, seq, commandLimit); !ok {
		s.T.FailNow()
	}
	askWork(s, control, fork.ID, "infork")
	checkModelProfile(s, 4, "quick", "low")
}
