package sessionlease

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
)

func TestRetiredGenerationCannotBecomeACurrentClaim(t *testing.T) {
	root := t.TempDir()
	m, err := New(root, lease.Local("one", "boot"), func() time.Time { return time.Unix(1, 0) })
	if err != nil {
		t.Fatal(err)
	}
	const key = "session"
	for range keepGenerations + 1 {
		holder, err := m.Acquire(key)
		if err != nil {
			t.Fatal(err)
		}
		if err := holder.Release(); err != nil {
			t.Fatal(err)
		}
	}
	base, _, err := m.keyFile(key)
	if err != nil {
		t.Fatal(err)
	}
	// Model a contender that still sees the name of the first generation as free.
	if err := m.publish(generationFile(base, 1)); err != nil {
		t.Fatal(err)
	}
	if err := commitGeneration(base, 1); !errors.Is(err, ErrBusy) {
		t.Fatalf("retired generation was accepted: %v", err)
	}
	snapshot, err := m.Inspect(key)
	if err != nil || snapshot.State != Released || filepath.Base(snapshot.file) != filepath.Base(generationFile(base, keepGenerations+1)) {
		t.Fatalf("latest claim after stale link: %+v, %v", snapshot, err)
	}
}
