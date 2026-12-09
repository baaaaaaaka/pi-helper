package sessionlease_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
)

func TestSweepReleasedGenerationsUseBoundedInodes(t *testing.T) {
	dir := t.TempDir()
	m := manager(t, dir, lease.Local("same", "kernel"), fixedClock)
	const visits = 32
	for range visits {
		mustRelease(t, acquire(t, m, sessionID))
	}
	entries, err := os.ReadDir(filepath.Join(dir, ".pih-locks"))
	if err != nil {
		t.Fatal(err)
	}
	const recordLimit = 4
	if len(entries) > recordLimit {
		t.Fatalf("%d acquisition/release cycles left %d lease files", visits, len(entries))
	}
}
