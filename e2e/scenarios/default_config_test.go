package scenarios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/model_cmds_test.go. Pi's settings supply the initial defaults.
func TestGlobalDefaultsFromTheConfig(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-DEFAULT-CONFIG", harness.Options{
		Guarantees: []string{"F-CTL-15", "UX:C5"},
		Title:      "the cxp config's defaults.model official:gpt-5-mini and defaults.reasoningEffort medium, written by an older release: `default status` shows them, a new chat runs on them",
		Budget:     120 * time.Second,
		NoStart:    true,
	})
	modelCount(s, 1)
	path := filepath.Join(s.Env.PiHome, "settings.json")
	settings := readSettings(t, path)
	settings["defaultModel"] = "quick"
	settings["defaultThinkingLevel"] = "medium"
	delete(settings, "modelThinkingLevels")
	settings["quietStartup"] = true
	data, err := json.Marshal(settings)
	testOK(t, err)
	testOK(t, os.WriteFile(path, data, 0o600))

	s.StartSUT()
	control := readyControlChat(s)
	expectCommand(s, control.ID, "default status", "Global defaults", "Configured selector: `fake/quick`", "Configured: `medium`")
	fresh, _ := newWorkChat(s, control, "fresh")
	askWork(s, control.ID, fresh.ID, "fresh")
	checkModelProfile(s, 1, "quick", "medium")
	expectCommand(s, control.ID, "default effort set low", "Global default effort: `low`", "Previous configured effort: `medium`")
	settings = readSettings(t, path)
	if settings["defaultProvider"] != "fake" || settings["defaultModel"] != "quick" ||
		settings["defaultThinkingLevel"] != "low" || settings["quietStartup"] != true {
		t.Errorf("updating defaults changed unrelated Pi settings: %v", settings)
	}
}

func readSettings(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := readDocument(path)
	testOK(t, err)
	var settings map[string]any
	testOK(t, json.Unmarshal([]byte(data), &settings))
	return settings
}
