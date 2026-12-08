package scenarios

import (
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/model_cmds_test.go
func TestEffortCommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-EFFORT", harness.Options{
		Guarantees: []string{"F-TRN-8", "UX:C3", "UX:R2"},
		Title:      "`effort status|list|set|reset` in a Work chat and in the Control chat, with v0.1.20's texts; the next turn uses the effort",
		Budget:     180 * time.Second,
	})
	modelCount(s, 4)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "effort")

	expectCommand(s, work.ID, "effort", "Current chat effort (Work)", "Effective for next turn: `medium`", "Source: Pi runtime default",
		"Model for this chat: `fake/probe`", "Model-advertised default: `medium`", "Available: off, minimal, low, medium, high")
	expectCommand(s, work.ID, "efforts", "Current chat effort choices for Probe:", "- `medium` (current, model-advertised default)",
		"Use `effort set <value>` to switch this chat.")
	expectCommand(s, work.ID, "helper effort set", "usage: `effort set <value>`")
	expectCommand(s, work.ID, "helper effort set high", "Reasoning effort updated for this Work chat", "Previous: `unset`",
		"Effective for next turn: `high`", "Model: `fake/probe`", "Source: chat override")
	askWork(s, control.ID, work.ID, "high")
	checkModelProfile(s, 1, "probe", "high")
	expectCommand(s, work.ID, "helper effort low", "Reasoning effort updated", "Previous: `high`", "Effective for next turn: `low`")
	expectCommand(s, work.ID, "helper model effort status", "Current chat effort (Work)", "Effective for next turn: `low`", "Source: chat override")
	expectCommand(s, work.ID, "helper effort turbo", "is not supported by model", `reasoning effort "turbo" is not supported by model "fake/probe"`)
	expectCommand(s, work.ID, "helper effort help", "Reasoning effort commands:", "`effort reset`")
	expectCommand(s, work.ID, "helper effort reset", "Reasoning effort updated", "Effective for next turn: `medium`", "Source: model-advertised default")
	askWork(s, control.ID, work.ID, "medium")
	checkModelProfile(s, 2, "probe", "medium")

	checkControlEffort(s, control.ID, work.ID)
}

func TestThinkingRejectsUnsupportedLevel(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "PI-THINKING-LEVEL", harness.Options{
		Guarantees: []string{"UX:C3", "UX:R2"},
		Title:      "thinking rejects a level that the selected Pi model does not support",
		Golden:     harness.GoldenOptions{Skip: "Pi-specific alias and model capability checks have no cxp transcript."},
	})
	modelCount(s, 0)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "thinking")
	expectCommand(s, work.ID, "model use fake/quick", "Model profile switched", "fake/quick")
	expectCommand(s, work.ID, "thinking set high", "not supported", "high", "low")
}

func checkControlEffort(s *scenario, control, work string) {
	expectCommand(s, control, "effort", "Current chat effort (Control)", "Effective for next turn: `low`", "Source: helper fallback")
	expectCommand(s, control, "effort set high", "Reasoning effort updated for this Control chat", "Effective for next turn: `high`",
		"Applies to turns that start after this change")
	ctl := s.Token("ctlhigh")
	answerPrompt(s, control, "ask what is "+ctl+"?", ctl)
	checkModelProfile(s, 3, "probe", "high")
	expectCommand(s, control, "efforts", "Current chat effort choices for Probe:", "- `high` (current)")
	expectCommand(s, control, "effort reset", "Reasoning effort updated for this Control chat", "Effective for next turn: `medium`")
	askWork(s, control, work, "after")
	checkModelProfile(s, 4, "probe", "medium")
}
func askWork(s *scenario, control, chat, label string) string {
	s.T.Helper()
	token := s.Token(label)
	answerPrompt(s, chat, "Please answer "+token, token)
	awaitMessage(s, control, token)
	return token
}
