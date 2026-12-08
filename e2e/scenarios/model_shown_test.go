package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/model_cmds_test.go
func TestModelShownIsTheModelRun(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "MODEL-SHOWN", harness.Options{
		Guarantees: []string{"F-TRN-7", "UX:H5", "UX:C3", "UX:C6"},
		Title:      "with another model in Codex's config.toml, a chat's turns run with the model and effort `model status` shows, and the footer names them",
		Budget:     120 * time.Second,
		NoStart:    true,
	})
	modelCount(s, 3)
	settings, err := readDocument(filepath.Join(s.Env.PiHome, "settings.json"))
	testOK(t, err)
	settings = strings.Replace(settings, `"defaultThinkingLevel":"medium"`, `"defaultThinkingLevel":"high"`, 1)
	testOK(t, os.WriteFile(filepath.Join(s.Env.PiHome, "settings.json"), []byte(settings), 0o600))

	s.StartSUT()
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "shown")

	expectCommand(s, work.ID, "model", "Chat: Work", "fake/probe", "high")
	checkShownModel(s, work.ID, "work", 1, "probe", "high")
	awaitMessage(s, control.ID, "Request: Please answer")

	expectCommand(s, work.ID, "helper model switch fake/quick", "Model profile switched for this Work chat", "fake/quick")
	expectCommand(s, work.ID, "model", "fake/quick", "low")
	checkShownModel(s, work.ID, "mini", 2, "quick", "low")
	s.Require("both Work completion notices are delivered", commandLimit, func() (bool, string) {
		n := len(s.SUTMessagesContaining(control.ID, "✅ Pi finished"))
		return n == 2, fmt.Sprint(n)
	})
	expectCommand(s, control.ID, "model", "Chat: Control", "fake/probe")
	token := s.Token("ctl")
	answerPrompt(s, control.ID, "ask what is "+token+"?", token)
	checkModelProfile(s, 3, "probe", "high")
}

func checkShownModel(s *scenario, chat, label string, seq int, model, effort string) {
	token := s.Token(label)
	answerPrompt(s, chat, "Please answer "+token, token)
	checkModelProfile(s, seq, model, effort)
	matches := s.SUTMessagesContaining(chat, answerFor(token))
	s.Check("answer footer names the model that received the request",
		len(matches) == 1 && strings.Contains(matches[0].PlainText(), "model - fake/"+model),
		"model - fake/"+model, fmt.Sprint(s.Transcript(chat, 3)))
}
