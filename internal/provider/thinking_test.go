package provider

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestVersionedUnsupportedThinkingLevels(t *testing.T) {
	m := fixture(t).Models[0]
	db, err := store.OpenWith(filepath.Join(t.TempDir(), "core.sqlite"), store.Options{Now: func() time.Time { return time.Unix(1, 0) }, Entropy: bytes.NewReader(make([]byte, 32)), PIDAlive: func(int) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := db.Acquire(store.Ident{Host: "test", PID: 1, BootID: "boot"}); err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *store.Tx) error {
		return RecordUnsupported(tx, "fake", "1", m.ID, Low)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = db.Read(func(tx *store.Tx) error {
		assertLevels(t, tx, m, "1", []Level{Off, Minimal, High, Max})
		assertLevels(t, tx, m, "2", []Level{Off, Minimal, Low, High, Max})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertLevels(t *testing.T, tx *store.Tx, m Model, version string, want []Level) {
	t.Helper()
	levels, err := SupportedLevels(tx, "fake", version, m)
	if err != nil || !slices.Equal(levels, want) {
		t.Fatalf("version %s: %v %v", version, levels, err)
	}
	if CheckLevel(Medium, levels) == nil {
		t.Fatal("unsupported level accepted")
	}
	wantNearest := High
	got, err := NearestLevel(Medium, levels)
	if err != nil || got != wantNearest {
		t.Fatalf("nearest: %s %v", got, err)
	}
}
