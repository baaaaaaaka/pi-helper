package scenarios

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/model_cmds_test.go
func TestControlModelCommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-MODEL-CTL", harness.Options{
		Guarantees: []string{"F-TRN-7", "UX:C1", "UX:G3"},
		Title:      "`model status|list|switch|reset` in the Control chat change the control questions' model, with v0.1.20's texts",
		Budget:     120 * time.Second,
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	expectCommand(s, control.ID, "model", "Chat: Control", "Effective effort:", "fake/probe")
	expectCommand(s, control.ID, "model list", "Verified models", "Current chat model (Control)", "fake/quick")
	expectCommand(s, control.ID, "model switch fake/quick", "Model profile switched for this Control chat", "fake/quick")

	token := s.Token("ctlmini")
	answerPrompt(s, control.ID, "ask what is "+token+"?", token)
	req := modelRequest(s, 1)
	var model struct {
		ID     string `json:"model"`
		Effort string `json:"reasoning_effort"`
	}
	testOK(t, json.Unmarshal([]byte(req.Body), &model))
	s.Check("a control question runs on the Control chat's model", model.ID == "quick" && model.Effort == "low",
		"quick, low", fmt.Sprintf("model=%q effort=%q", model.ID, model.Effort))

	expectCommand(s, control.ID, "model default", "Global defaults moved to the Control-only")
	expectCommand(s, control.ID, "model fork fake/quick", "Model commands:")
	expectCommand(s, control.ID, "model reset", "Model profile switched for this Control chat", "Selection: global default")
}

func expectCommand(s *scenario, chat, text, first string, rest ...string) string {
	s.T.Helper()
	got, ok := command(s, chat, text, plainCommandPart(first))
	if !ok {
		s.T.FailNow()
	}
	norm := html.UnescapeString(harness.NormalizeSpace(got))
	for _, part := range rest {
		s.Check("reply to "+text+" contains "+part, strings.Contains(norm, plainCommandPart(part)), part, clip(norm, 400))
	}
	return norm
}

func plainCommandPart(text string) string {
	return harness.NormalizeSpace(strings.TrimPrefix(strings.ReplaceAll(text, "`", ""), "- "))
}
