package sessionlease_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
)

const sessionID = "session-1"

func fixedClock() time.Time { return time.Unix(1_800_000_000, 0) }

func manager(t testing.TB, root string, ident lease.Ident, clock func() time.Time) *sessionlease.Manager {
	t.Helper()
	m, err := sessionlease.New(root, ident, clock)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func acquire(t testing.TB, m *sessionlease.Manager, key string) *sessionlease.Holder {
	t.Helper()
	h, err := m.Acquire(key)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func busy(t *testing.T, m *sessionlease.Manager, key string) {
	t.Helper()
	if h, err := m.Acquire(key); !errors.Is(err, sessionlease.ErrBusy) || h != nil {
		t.Fatalf("Acquire(%q): holder=%v err=%v", key, h, err)
	}
}

func inspect(t testing.TB, m *sessionlease.Manager, key string) sessionlease.Snapshot {
	t.Helper()
	s, err := m.Inspect(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustRelease(t testing.TB, h interface{ Release() error }) {
	t.Helper()
	if err := h.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteLeaseRequiresExplicitRelease(t *testing.T) {
	root := t.TempDir()
	remoteID := lease.Ident{Host: "other", Boot: "other-boot", PID: 1}
	remote := manager(t, root, remoteID, fixedClock)
	h := acquire(t, remote, sessionID)
	now := fixedClock().Add(365 * 24 * time.Hour)
	local := manager(t, root, lease.Local("local", "local-boot"), func() time.Time { return now })

	busy(t, local, sessionID)
	old := inspect(t, local, sessionID)
	if old.State != sessionlease.Held || old.Owner != remoteID || !old.ClaimedAt.Equal(fixedClock()) {
		t.Fatalf("remote holder: %+v", old)
	}
	mustRelease(t, old)
	next := acquire(t, local, sessionID)
	mustRelease(t, h)
	mustRelease(t, old)
	busy(t, remote, sessionID)
	mustRelease(t, next)
}

func TestInspectDoesNotCreateLockDirectory(t *testing.T) {
	root := t.TempDir()
	m := manager(t, root, lease.Local("local", "local-boot"), fixedClock)
	if s := inspect(t, m, sessionID); s.State != sessionlease.Available {
		t.Fatalf("unclaimed key: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(root, ".pih-locks")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Inspect changed filesystem: %v", err)
	}
}

func TestPathPromotionPreservesBothLocksUntilPublication(t *testing.T) {
	root := t.TempDir()
	self := lease.Local("local", "local-boot")
	m := manager(t, root, self, fixedClock)
	opener := manager(t, root, self, fixedClock)
	path := filepath.Join(root, "session.jsonl")
	alias := root + string(filepath.Separator) + "." + string(filepath.Separator) + filepath.Base(path)
	pathHolder := acquire(t, m, alias)

	busy(t, opener, path)
	blockingID := acquire(t, opener, sessionID)
	if id, err := pathHolder.Promote(sessionID); !errors.Is(err, sessionlease.ErrBusy) || id != nil {
		t.Fatalf("blocked Promote: holder=%v err=%v", id, err)
	}
	busy(t, opener, path)
	mustRelease(t, blockingID)
	idHolder, err := pathHolder.Promote(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	busy(t, opener, path)
	busy(t, opener, sessionID)

	header := []byte("{\"type\":\"session\",\"id\":\"" + sessionID + "\"}\n")
	staged := filepath.Join(root, "unpublished")
	if err := os.WriteFile(staged, header, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged, path); err != nil {
		t.Fatal(err)
	}
	mustRelease(t, pathHolder)
	reopened := acquire(t, opener, path)
	if got, err := os.ReadFile(path); err != nil || string(got) != string(header) {
		t.Fatalf("reopen: %q %v", got, err)
	}
	if id, err := reopened.Promote(sessionID); !errors.Is(err, sessionlease.ErrBusy) || id != nil {
		t.Fatalf("published session has two writers: holder=%v err=%v", id, err)
	}
	mustRelease(t, reopened)
	mustRelease(t, idHolder)
	mustRelease(t, acquire(t, opener, sessionID))
}

func TestRepeatedGenerations(t *testing.T) {
	m := manager(t, t.TempDir(), lease.Local("local", "local-boot"), fixedClock)
	const generations = 17
	for range generations {
		h := acquire(t, m, sessionID)
		busy(t, m, sessionID)
		mustRelease(t, h)
		if s := inspect(t, m, sessionID); s.State != sessionlease.Released {
			t.Fatalf("released key: %+v", s)
		}
	}
}

func BenchmarkInspect(b *testing.B) {
	m := manager(b, b.TempDir(), lease.Local("local", "local-boot"), fixedClock)
	h := acquire(b, m, sessionID)
	b.Cleanup(func() { mustRelease(b, h) })
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		inspect(b, m, sessionID)
	}
}

func BenchmarkAcquireRelease(b *testing.B) {
	m := manager(b, b.TempDir(), lease.Local("local", "local-boot"), fixedClock)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		mustRelease(b, acquire(b, m, sessionID))
	}
}

func TestSameHostnameDifferentBootDoesNotStealSession(t *testing.T) {
	root := t.TempDir()
	at := func() time.Time { return time.Unix(1, 0) }
	local := lease.Local("duplicate-hostname", "kernel-local")
	remote := local
	remote.Boot = "kernel-other"
	old := acquire(t, manager(t, root, remote, at), sessionID)
	defer mustRelease(t, old)
	busy(t, manager(t, root, local, fixedClock), sessionID)
}
