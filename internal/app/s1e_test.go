package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
)

func TestSweepSharedMountPathsMustContend(t *testing.T) {
	shared := t.TempDir()
	alias := filepath.Join(t.TempDir(), "other-mount")
	if err := os.Symlink(shared, alias); err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Unix(123, 0) }
	makeManager := func(dir string, host string) *sessionlease.Manager {
		mgr, err := sessionlease.New(dir, lease.Ident{Host: host, PID: 1}, now)
		if err != nil {
			t.Fatal(err)
		}
		return mgr
	}
	a, b := makeManager(shared, "A"), makeManager(alias, "B")
	first, err := a.Acquire(hostSessionKey(shared, session.SessionID{Path: filepath.Join(shared, "work.jsonl"), HeaderID: "work"}))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	second, err := b.Acquire(hostSessionKey(alias, session.SessionID{Path: filepath.Join(alias, "work.jsonl"), HeaderID: "work"}))
	if second != nil {
		defer second.Release()
	}
	if !errors.Is(err, sessionlease.ErrBusy) {
		t.Fatalf("different mount paths on one lock directory granted two ID leases: %v", err)
	}
}

func TestSweepManagedRemoteInputIsClaimed(t *testing.T) {
	mail, err := exchange.Open(filepath.Join(t.TempDir(), "core.sqlite"))
	testOK(t, err)
	defer mail.Close()
	req := exchange.HostRequest{ID: "remote-turn", Host: "B", SessionPath: "/sessions/work.jsonl", SessionID: "work", Message: "test"}
	testOK(t, mail.SubmitHost(req))
	now := time.Unix(123, 0)
	rt := teamsRuntime{
		cfg:  &TeamsConfig{Anchor: filepath.Join(t.TempDir(), "core.sqlite")},
		self: lease.Ident{Host: req.Host}, log: &diagnostics{out: io.Discard, now: func() time.Time { return now }}, mail: mail,
		hosts: &hostPool{cfg: Config{AgentDir: t.TempDir()}}, now: func() time.Time { return now },
	}
	rt.hostInbox().drain(t.Context(), "")
	_, found, err := mail.HostResult(req.ID)
	if err != nil || !found {
		t.Fatalf("daemon mailbox pass produced no host receipt: found=%t err=%v", found, err)
	}
}
