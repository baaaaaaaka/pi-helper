package piagent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

type stoppedHosts struct{ HostControl }

func (stoppedHosts) WriterStopped(session.SessionID) (bool, error) { return true, nil }

func TestSteerObservationSettlesAfterWriterStopped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"session","version":3,"id":"session","cwd":"/work"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a := New(Config{Hosts: stoppedHosts{}})
	got, stopped, err := a.ObserveSteer(t.Context(), 1, lookupTestThread(t, path), "steer", "run-without-end")
	if got != "" || !stopped || err != nil {
		t.Fatalf("ObserveSteer = %q, %t, %v", got, stopped, err)
	}
}

func TestCurrentTurnKeepsMigratedThreadBinding(t *testing.T) {
	old := ThreadID(session.SessionID{Path: filepath.Join(t.TempDir(), "old", "session"), HeaderID: "session"})
	newTarget := target{Path: filepath.Join(t.TempDir(), "new", "session"), ID: "session"}
	a := New(Config{})
	run := newAttempt(newTarget, "turn", Endpoint{})
	run.track(event{Type: "run_start", Target: newTarget, RunID: "turn"})
	// The attempt observes the resolved path while the engine retains its binding.
	a.active[1] = run
	run.thread = old
	if got := a.CurrentTurn(1, old); got != "turn" {
		t.Fatalf("CurrentTurn = %q, want turn", got)
	}
}

func TestHostCapacityReportsQueueableOutcome(t *testing.T) {
	out, err := hostStartFailure(context.Background(), ErrHostCapacity)
	if err != nil || !out.NotStarted || out.ActiveWriter || !out.HostCapacity {
		t.Fatalf("host capacity = %+v, %v", out, err)
	}
}
