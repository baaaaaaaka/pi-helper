package hostctl_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/baaaaaaaka/pi-helper/internal/local/hostctl"
)

type quitLease struct {
	path    string
	release func()
}

func (l quitLease) Endpoint() attach.Endpoint { return attach.Endpoint{Path: l.path} }
func (l quitLease) Release()                  { l.release() }

type quittingHost struct {
	*host
	lease quitLease
}

func (h *quittingHost) Reserve(hostctl.Reservation) (hostctl.Lease, error) {
	return h.lease, nil
}

func TestAcquireReplacesHostAfterNativeQuit(t *testing.T) {
	dir := t.TempDir()
	old := &quittingHost{host: &host{done: make(chan struct{})}}
	old.lease = quitLease{path: filepath.Join(dir, "old"), release: func() {}}
	next := &quittingHost{host: &host{done: make(chan struct{})}}
	next.lease = quitLease{path: filepath.Join(dir, "next"), release: func() {}}
	for _, h := range []*quittingHost{old, next} {
		if err := os.WriteFile(h.lease.path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	started := false
	pool, err := hostctl.New(hostctl.Config{
		MaxHosts: 1, MemoryBudget: 1, PeakRSS: 1,
		Now:         func() time.Time { return time.Unix(1, 0) },
		ReportCrash: func(hostctl.Crash) {},
		Start: func(context.Context, hostctl.Reservation) (hostctl.Host, error) {
			if !started {
				started = true
				return old, nil
			}
			select {
			case <-old.Done():
			default:
				t.Fatal("replacement started before its predecessor exited")
			}
			return next, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := hostctl.Reservation{Session: session.SessionID{Path: "session"}}
	initial, err := pool.Acquire(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	initial.Release()
	if err := os.Remove(old.lease.path); err != nil {
		t.Fatal(err)
	}
	// The child can finish shutdown only after the unused reservation is released.
	old.lease.release = func() { close(old.done) }
	reopened, err := pool.Acquire(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer close(next.done)
	defer reopened.Release()
	if reopened.Endpoint().Path != next.lease.path {
		t.Fatalf("acquired retired endpoint %s", reopened.Endpoint().Path)
	}
}
