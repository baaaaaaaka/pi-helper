package engine

import (
	"context"
	"testing"
	"time"
)

// Give the test time to report the failed condition and clean up before
// the package timeout. A disabled package timeout also disables this guard.
func testDeadline(t *testing.T) <-chan struct{} {
	return waitContext(t).Done()
}

func waitContext(t *testing.T) context.Context {
	deadline, ok := t.Deadline()
	if !ok {
		return t.Context()
	}
	slack := min(5*time.Second, max(0, time.Until(deadline)/10))
	ctx, cancel := context.WithDeadline(t.Context(), deadline.Add(-slack))
	t.Cleanup(cancel)
	return ctx
}

func waitUntil(deadline <-chan struct{}, ready func() bool) bool {
	const interval = 10 * time.Millisecond
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for !ready() {
		select {
		case <-ticker.C:
		case <-deadline:
			return ready()
		}
	}
	return true
}

func (r *rig) wait(what string, ready func() bool) {
	r.t.Helper()
	if !waitUntil(testDeadline(r.t), ready) {
		r.t.Fatalf("timed out waiting for %s", what)
	}
}
