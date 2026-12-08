package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func testIdent(pid int) Ident {
	return Ident{Host: "h1", InstallHost: "h1", PID: pid, BootID: "boot-1"}
}

func (c *clock) now() time.Time { return c.t }
func newClock() *clock          { return &clock{t: time.UnixMilli(1_800_000_000_000)} }

func mustT(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t testing.TB, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("error = %v, want %v", err, target)
	}
}

func openAt(t testing.TB, path string, c *clock) *Store {
	t.Helper()
	s, err := OpenWith(path, Options{Now: c.now, PIDAlive: func(int) bool { return true }})
	mustT(t, err)
	t.Cleanup(func() { mustT(t, s.Close()) })
	return s
}

func openTest(t testing.TB) (*Store, *clock) {
	t.Helper()
	c := newClock()
	s := openAt(t, filepath.Join(t.TempDir(), "core.sqlite"), c)
	_, err := s.Acquire(Ident{Host: "a", PID: 1, BootID: "boot"})
	mustT(t, err)
	return s, c
}

func newWork(t testing.TB, s *Store, label string) int64 {
	t.Helper()
	var id int64
	mustT(t, s.Update(func(tx *Tx) error {
		a, err := tx.SaveAccount(Account{Channel: "teams", ExternalID: "owner"})
		if err != nil {
			return err
		}
		th, err := tx.CreateThread(label)
		if err != nil {
			return err
		}
		id, err = tx.Bind(Binding{AccountID: a, ThreadID: th, ChatID: label})
		return err
	}))
	return id
}

func out(key, kind string) OutMsg { return OutMsg{DeliveryKey: key, Kind: kind, Body: "body " + key} }

func countWhere(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	mustT(t, s.r.QueryRow(q, args...).Scan(&n))
	return n
}
