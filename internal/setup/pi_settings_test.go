package setup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPiSettingsRetriesAfterAbandonedLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json.lock")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Unix(100, 0)
	if err := os.Chtimes(path, start, start); err != nil {
		t.Fatal(err)
	}
	update := func(settings map[string]json.RawMessage) {
		setPiSetting(settings, "defaultProvider", "fixture")
	}
	if err := editPiSettings(dir, func() time.Time { return start }, update); !errors.Is(err, os.ErrExist) {
		t.Fatalf("fresh lock: %v", err)
	}
	if err := editPiSettings(dir, func() time.Time { return start.Add(piSettingsLockStale + time.Second) }, update); err != nil {
		t.Fatalf("abandoned lock: %v", err)
	}
	settings, err := readPiSettings(filepath.Join(dir, "settings.json"))
	if err != nil || string(settings["defaultProvider"]) != `"fixture"` {
		t.Fatalf("settings: %v, %v", settings, err)
	}
}
