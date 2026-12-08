package asr

import (
	"slices"
	"sync"
	"testing"
	"time"
)

type manualClock struct {
	mu     sync.Mutex
	at     time.Time
	timers []*manualTimer
}

type manualTimer struct {
	clock  *manualClock
	at     time.Time
	fn     func()
	active bool
}

func newManualClock() *manualClock { return &manualClock{at: time.Unix(60, 0)} }

func (c *manualClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *manualClock) afterFunc(delay time.Duration, fn func()) timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &manualTimer{clock: c, at: c.at.Add(delay), fn: fn, active: true}
	c.timers = append(c.timers, t)
	return t
}

func (t *manualTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	wasActive := t.active
	t.active = false
	return wasActive
}

func (t *manualTimer) Reset(delay time.Duration) bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	wasActive := t.active
	t.at, t.active = t.clock.at.Add(delay), true
	return wasActive
}

func (c *manualClock) advance(delay time.Duration) {
	c.mu.Lock()
	c.at = c.at.Add(delay)
	timers := slices.Clone(c.timers)
	c.mu.Unlock()
	for _, t := range timers {
		c.mu.Lock()
		due := t.active && !t.at.After(c.at)
		if due {
			t.active = false
		}
		c.mu.Unlock()
		if due {
			t.fn()
		}
	}
}

func TestInactivityResetsWhenDownloadProgresses(t *testing.T) {
	clock := newManualClock()
	cfg := ManagedConfig{now: clock.now, afterFunc: clock.afterFunc}
	expirations := 0
	timer := cfg.inactivity(time.Minute, func() { expirations++ })
	for range 3 {
		clock.advance(30 * time.Second)
		timer.touch()
		if expirations != 0 {
			t.Fatal("setup timed out during a progressing download")
		}
	}
	clock.advance(time.Minute)
	if expirations != 1 {
		t.Fatalf("idle setup expired %d times, want 1", expirations)
	}
	timer.stop()
}
