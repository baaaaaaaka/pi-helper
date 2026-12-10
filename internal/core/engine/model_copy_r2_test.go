package engine

import (
	"strings"
	"testing"
)

func TestPiModelEffortAndDefaultCopy(t *testing.T) {
	t.Parallel()
	model := Model{ID: "example/quick", DisplayName: "Quick", Default: true, Efforts: []string{"off", "high"}, Effort: "high"}
	c := modelChat{kind: "Work", running: true, models: []Model{model}}
	for _, test := range []struct{ name, got, want string }{
		{"model list", c.modelListText(), "Pi models\n  - Quick (`example/quick`) [Pi default]"},
		{"active status", c.modelStatusText(), "Switchable: yes."},
		{"effort status", c.effortStatusText(model, true), "Applies to: turns that start after a change in this chat."},
		{"effort list", c.effortListText(model), "`off`"},
		{"default status", defaultModelStatus(c.models, c.defs), "Provider: `example`\nSource: Pi default"},
		{"default effort", defaultEffortStatus(c.models, c.defs), "Applies to: newly created Teams chats; existing chats are unchanged."},
		{"work help", modelWorkUsage(), "show this chat's effective model first, then verified profiles"},
		{"control help", modelControlUsage(), "show this chat's effective model first, then verified models (global default is labeled separately)"},
		{"effort help", reasoningEffortUsage(), "`effort set <value>` - switch this chat\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if !strings.Contains(test.got, test.want) {
				t.Errorf("missing %q in %q", test.want, test.got)
			}
			for _, stale := range []string{"Pi Official", "Pi account default", "Official Pi models", "active task is interrupted", "active work is interrupted"} {
				if strings.Contains(test.got, stale) {
					t.Errorf("stale %q in %q", stale, test.got)
				}
			}
		})
	}
}
