//go:build linux

package nfs

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
)

const sessionID = "session"

func TestSessionWriter(t *testing.T) {
	root, role := scenario(t)
	self := identity(t)
	now := time.Unix(1_800_000_000, 0)
	if self.Host == "host-b" {
		now = now.Add(24 * time.Hour)
	}
	m, err := sessionlease.New(root, self, func() time.Time { return now })
	check(t, err)
	path := filepath.Join(root, "session.jsonl")
	anchor := filepath.Join(root, "heartbeat.sqlite")
	switch role {
	case "writer":
		holdSession(t, m, path, anchor)
	case "busy":
		requireSessionBusy(t, m)
	case "stale":
		prior, err := lease.Read(anchor)
		check(t, err)
		if prior.Current.Host != "host-a" || prior.Head.State != lease.Active {
			t.Fatalf("cannot observe stalled heartbeat: %+v", prior)
		}
		h := takeLease(t, anchor)
		if h.Plan().FromGen != prior.CurrentGen || h.Gen() <= prior.CurrentGen || h.Plan().InPlace {
			t.Fatalf("wanted a takeover after A stopped renewing: %+v", h.Plan())
		}
		check(t, h.Activate())
		requireSessionBusy(t, m)
	case "released":
		h, err := m.Acquire(sessionID)
		check(t, err)
		t.Cleanup(func() { check(t, h.Release()) })
		appendSession(t, path, "b\n")
		data, err := os.ReadFile(path)
		check(t, err)
		if string(data) != "a-start\na-resume\nb\n" {
			t.Fatalf("session writes = %q", data)
		}
	default:
		t.Fatalf("unknown role %q", role)
	}
}

func requireSessionBusy(t *testing.T, m *sessionlease.Manager) {
	t.Helper()
	h, err := m.Acquire(sessionID)
	if h != nil || !errors.Is(err, sessionlease.ErrBusy) {
		t.Fatalf("second writer: holder %v, error %v", h, err)
	}
	s, err := m.Inspect(sessionID)
	check(t, err)
	if s.State != sessionlease.Held || s.Owner.Host != "host-a" {
		t.Fatalf("session holder changed: %+v", s)
	}
}

func holdSession(t *testing.T, m *sessionlease.Manager, path, anchor string) {
	t.Helper()
	resume, stopResume := signal.NotifyContext(t.Context(), syscall.SIGUSR1)
	defer stopResume()
	release, stopRelease := signal.NotifyContext(t.Context(), syscall.SIGUSR2)
	defer stopRelease()
	heartbeat := takeLease(t, anchor)
	check(t, heartbeat.Activate())
	h, err := m.Acquire(sessionID)
	check(t, err)
	t.Cleanup(func() { check(t, h.Release()) })
	appendSession(t, path, "a-start\n")
	fmt.Printf("session writer ready %d\n", os.Getpid())
	<-resume.Done()
	check(t, t.Context().Err())
	if err := heartbeat.Check(); !errors.Is(err, lease.ErrFenced) {
		t.Fatalf("resumed heartbeat lease should be fenced: %v", err)
	}
	appendSession(t, path, "a-resume\n")
	fmt.Println("session writer resumed")
	<-release.Done()
	check(t, t.Context().Err())
}

func appendSession(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	check(t, err)
	_, err = f.WriteString(text)
	check(t, errors.Join(err, f.Sync(), f.Close()))
}
