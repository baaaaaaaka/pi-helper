package sessionlease

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
)

func TestUpgradeRC3SessionWriter(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "project", "work.jsonl")
	at := time.Unix(123, 0)
	self := lease.Ident{Host: "new", Boot: "new-boot", PID: 1}
	old := lease.Ident{Host: "old", Boot: "old-boot", PID: 2}
	m, err := New(root, self, func() time.Time { return at })
	requireUpgrade(t, err)
	requireUpgrade(t, os.Mkdir(m.dir, 0700))
	record, err := encodeRecord(old, at)
	requireUpgrade(t, err)
	oldID := fmt.Sprintf("%x", sha256.Sum256([]byte(path+"\x00work")))
	for _, file := range [...]string{
		filepath.Join(m.dir, fmt.Sprintf("path-%x.lease", sha256.Sum256([]byte(path)))),
		filepath.Join(m.dir, fmt.Sprintf("id-%x.lease", sha256.Sum256([]byte(oldID)))),
	} {
		requireUpgrade(t, os.WriteFile(file, record, 0600))
		got, err := m.InspectSession(path, "work")
		if err != nil || got.State != Held || got.Owner != old {
			t.Fatalf("rc.3 writer = %+v, %v", got, err)
		}
		requireUpgrade(t, release(file))
	}
	got, err := m.InspectSession(path, "work")
	if err != nil || got.State == Held {
		t.Fatalf("released rc.3 writer = %+v, %v", got, err)
	}
}

func requireUpgrade(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
