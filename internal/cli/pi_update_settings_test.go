package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestManagedUpdateKeepsPiSettings(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		command     []string
	}{
		{"default", `{"theme":"dark"}`, []string{"pih", "--upgrade-pi", "{version}"}},
		{"custom", `{"theme":"dark","selfUpdateCommand":["custom"]}`, []string{"custom"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			if err := os.WriteFile(path, []byte(tc.input), 0600); err != nil {
				t.Fatal(err)
			}
			if err := configureManagedPiUpdate(dir); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var settings map[string]json.RawMessage
			if err := json.Unmarshal(data, &settings); err != nil {
				t.Fatal(err)
			}
			var command []string
			if err := json.Unmarshal(settings["selfUpdateCommand"], &command); err != nil {
				t.Fatal(err)
			}
			if string(settings["theme"]) != `"dark"` || !slices.Equal(command, tc.command) {
				t.Fatalf("settings = %v", settings)
			}
		})
	}
}
