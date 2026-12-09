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

func TestPiSettingsDoesNotReclaimLiveWriter(t *testing.T) {
	dir := t.TempDir()
	start := time.Unix(100, 0)
	updateClock := func() time.Time { return start }
	err := editPiSettings(dir, updateClock, func(settings map[string]json.RawMessage) {
		lock := filepath.Join(dir, "settings.json.lock")
		if err := os.Chtimes(lock, start, start); err != nil {
			t.Fatal(err)
		}
		later := func() time.Time { return start.Add(piSettingsLockStale + time.Second) }
		err := editPiSettings(dir, later, func(other map[string]json.RawMessage) {
			setPiSetting(other, "second", "value")
		})
		if !errors.Is(err, os.ErrExist) {
			t.Errorf("concurrent writer = %v, want busy", err)
		}
		setPiSetting(settings, "first", "value")
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := editPiSettings(dir, updateClock, func(settings map[string]json.RawMessage) {
		setPiSetting(settings, "second", "value")
	}); err != nil {
		t.Fatal(err)
	}
	settings, err := readPiSettings(filepath.Join(dir, "settings.json"))
	if err != nil || len(settings) != 2 {
		t.Fatalf("settings = %v, %v", settings, err)
	}
}
