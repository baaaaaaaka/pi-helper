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

// newVirtualRig runs inside a synctest bubble. Work must finish before
// the sender's maintenance fallback could recover a missing wake.
func newVirtualRig(t *testing.T, tweak ...func(*Config)) *rig {
	t.Helper()
	const waitLimit = 30 * time.Second
	r := newUnstartedRig(t, append(tweak, func(c *Config) {
		c.Timing.Maintenance = 2 * waitLimit
	})...)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	t.Cleanup(cancel)
	r.waitDone = ctx.Done()
	r.openAndRun()
	return r
}

func (r *rig) wait(what string, ready func() bool) {
	r.t.Helper()
	deadline := r.waitDone
	if deadline == nil {
		deadline = testDeadline(r.t)
	}
	if !waitUntil(deadline, ready) {
		r.t.Fatalf("timed out waiting for %s", what)
	}
}
