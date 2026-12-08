package hostctl

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"
)

type state uint8

const (
	stopped state = iota
	starting
	idle
	busy
	stopping
)

func (s state) exits() uint8 {
	switch s {
	case stopped:
		return 1 << starting
	case starting:
		return 1<<idle | 1<<stopped
	case idle:
		return 1<<busy | 1<<stopping | 1<<stopped
	case busy:
		return 1<<idle | 1<<stopped
	case stopping:
		return 1<<stopped | 1<<idle
	}
	return 0
}

func (s *session) move(next state) {
	if s.state.exits()&(1<<next) == 0 {
		panic(fmt.Sprintf("invalid host transition %d -> %d", s.state, next))
	}
	s.state = next
}

func (s *session) observe() Activity {
	a := s.host.Activity()
	switch {
	case a.busy() && s.state == idle:
		s.move(busy)
	case !a.busy() && s.state == busy:
		s.move(idle)
	}
	if a.LastUsed.After(s.last) {
		s.last = a.LastUsed
	}
	return a
}

func (s *session) recoverable(ctx context.Context) (Activity, bool, error) {
	if s.host == nil {
		return Activity{}, false, nil
	}
	select {
	case <-s.host.Done():
		return Activity{}, false, nil
	default:
	}
	if s.window != nil {
		select {
		case <-s.window.Done():
			s.window.release()
		default:
			return Activity{}, false, nil
		}
	}
	if host, ok := s.host.Host.(*processHost); ok {
		if err := host.refresh(ctx); err != nil {
			return Activity{}, false, fmt.Errorf("check idle %s: %w", s.key, err)
		}
	}
	a := s.observe()
	return a, s.state == idle, nil
}

func (c *Controller) live() []*session {
	c.mu.Lock()
	defer c.mu.Unlock()
	live := make([]*session, 0, c.used)
	for _, s := range c.sessions {
		if s.reserved {
			live = append(live, s)
		}
	}
	return live
}

type candidate struct {
	s    *session
	last time.Time
}

func (c *Controller) reserveAfterReap(ctx context.Context, requesting *session) error {
	var candidates []candidate
	var errs []error
	for _, s := range c.live() {
		if s == requesting || !s.mu.TryLock() {
			continue
		}
		_, ok, err := s.recoverable(ctx)
		if err != nil {
			errs = append(errs, err)
		}
		if ok {
			candidates = append(candidates, candidate{s: s, last: s.last})
		}
		s.mu.Unlock()
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.last.Equal(b.last) {
			return a.s.key < b.s.key
		}
		return a.last.Before(b.last)
	})
	for _, v := range candidates {
		if c.reserve(requesting) {
			return nil
		}
		if _, err := c.tryReap(ctx, v.s, v.last); err != nil {
			return err
		}
	}
	if c.reserve(requesting) {
		return nil
	}
	if len(errs) == 0 {
		return ErrCapacity
	}
	return errors.Join(append(errs, ErrCapacity)...)
}

// Reap is called by the daemon scheduler. An in-flight session operation
// defers that session to a later tick.
func (c *Controller) Reap(ctx context.Context) (int, error) {
	deadline := c.cfg.Now().Add(-IdleTimeout)
	n := 0
	var errs []error
	for _, s := range c.live() {
		ok, err := c.tryReap(ctx, s, deadline)
		if err != nil {
			errs = append(errs, err)
		}
		if ok {
			n++
		}
	}
	return n, errors.Join(errs...)
}

func (c *Controller) tryReap(ctx context.Context, s *session, deadline time.Time) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !s.mu.TryLock() {
		return false, nil
	}
	defer s.mu.Unlock()
	if s.last.After(deadline) {
		return false, nil
	}
	a, ok, err := s.recoverable(ctx)
	if err != nil {
		return false, err
	}
	if !ok || s.last.After(deadline) {
		return false, nil
	}
	s.move(stopping)
	h := s.host
	err = h.StopIfIdle(ctx, a)
	if err == nil {
		select {
		case <-h.Done():
			h.planned = true
			s.host = nil
			s.move(stopped)
			c.free(s)
			return true, nil
		default:
			err = errors.New("host stop returned before exit")
		}
	}
	s.move(idle)
	s.observe()
	if errors.Is(err, ErrInUse) {
		return false, nil
	}
	return false, fmt.Errorf("reclaim %s: %w", s.key, err)
}
