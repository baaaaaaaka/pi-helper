package scenarios

import (
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/model_cmds_test.go
func TestGlobalDefaults(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-DEFAULT", harness.Options{
		Guarantees: []string{"F-CTL-15", "UX:C5"},
		Title:      "`default status|model …|effort …` in the Control chat with v0.1.20's texts; new chats take the defaults, existing chats keep theirs",
		Budget:     180 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	old, _ := newWorkChat(s, control, "old")

	expectCommand(s, control.ID, "default", "Global defaults (Control chat only)", "Does not change: this Control chat or existing Work chats.",
		"Configured selector: `fake/probe`", "Source: global override", "Configured: `medium`", "Effective for new chats: `medium`")
	expectCommand(s, control.ID, "default model list", "Global default model choices", "Verified models", "- Quick (`fake/quick`)")
	expectCommand(s, control.ID, "default model set no-such-model", "Unknown model")
	expectCommand(s, control.ID, "default effort set high", "Global default effort: `high`", "Previous configured effort: `medium`")
	expectCommand(s, control.ID, "default model set fake/quick", "Global default model:", "fake/quick", "Previous selector: `fake/probe`",
		"Effective value for new chats: `fake/quick`",
		"Global default effort `high` is not supported by the selected model and was reset to `low`.")
	expectCommand(s, control.ID, "default effort list", "Global default effort choices for `fake/quick`", "- `low` (global override, model-advertised default)")
	expectCommand(s, control.ID, "default effort set medium", "Global default effort: `medium`", "Previous configured effort: `low`")
	expectCommand(s, control.ID, "default status", "Configured selector: `fake/quick`", "Source: global override", "Configured: `medium`")
	expectCommand(s, control.ID, "default effort set high", "is not supported by global default model", `reasoning effort "high" is not supported by global default model "fake/quick"`)
	expectCommand(s, control.ID, "default colour set red", "unknown global default", `unknown global default "colour"`)
	expectCommand(s, control.ID, "default model frob", "unknown default action", `unknown default action "frob"`)
	expectCommand(s, control.ID, "default model set", "usage: `default model set <value>`")
	expectCommand(s, control.ID, "default help", "Global default commands (Control chat only):")

	fresh, _ := newWorkChat(s, control, "fresh")
	askWork(s, control.ID, fresh.ID, "fresh")
	checkModelProfile(s, 1, "quick", "medium")
	expectCommand(s, fresh.ID, "helper model", "Selection: global default", "Effective effort: `medium` (global default)",
		"Global default for new chats: Pi Official (fake/quick)")
	askWork(s, control.ID, old.ID, "old")
	checkModelProfile(s, 2, "probe", "medium")
	expectCommand(s, old.ID, "helper default status", "can only be used in the Control chat")

	expectCommand(s, control.ID, "default model reset", "Global default model reset to the built-in Pi account default.", "Previous selector: `fake/quick`")
	expectCommand(s, control.ID, "default effort reset", "Global default effort reset (previous configured effort: `medium`).")
	expectCommand(s, control.ID, "default status", "Configured selector: `default`", "Configured: `unset`")
	askWork(s, control.ID, fresh.ID, "fresh2")
	checkModelProfile(s, 3, "quick", "medium")
}
