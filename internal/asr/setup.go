package asr

import (
	"context"
	"errors"
	"sync"
	"time"
)

const maxPendingVoices = 4096

var (
	errSetupStalled    = errors.New("setup stopped making progress")
	errSetupTotal      = errors.New("setup took too long")
	errDownloadStalled = errors.New("download stopped making progress")
)

type setupPhase uint8

const (
	setupCold setupPhase = iota
	setupRunning
	setupReady
	setupClosed
)

// transitionLocked runs under m.mu so phase and its associated fields move together.
func (m *Managed) transitionLocked(next setupPhase) {
	allowed := [...]uint8{
		setupCold:    1<<setupRunning | 1<<setupClosed,
		setupRunning: 1<<setupReady | 1<<setupCold | 1<<setupClosed,
		setupReady:   1<<setupCold | 1<<setupClosed,
		setupClosed:  1 << setupClosed,
	}
	if allowed[m.phase]&(1<<next) == 0 {
		panic("invalid ASR setup transition")
	}
	m.phase = next
}

type setupRun struct {
	done, preparing   chan struct{}
	notified, pending map[string]struct{}
	bytes             int64
	paths             *paths
	err               error
}

func (m *Managed) waitReady(ctx context.Context, req Request) (*paths, error) {
	run, p, err := m.beginSetup(req.Path)
	if run == nil {
		return p, err
	}
	preparing := run.preparing
	for {
		select {
		case <-preparing:
			m.notifyPreparing(run, req)
			preparing = nil
		case <-run.done:
			m.notifyPreparing(run, req)
			return m.setupResult(run, req.Path)
		case <-ctx.Done():
			m.notifyPreparing(run, req)
			m.mu.Lock()
			select {
			case <-run.done:
				m.mu.Unlock()
				return m.setupResult(run, req.Path)
			default:
			}
			if len(run.pending) < maxPendingVoices {
				run.pending[req.Path] = struct{}{}
			}
			m.mu.Unlock()
			return nil, newError(KindPreparing, "prepare voice recognition", ctx.Err(), "")
		}
	}
}

func (m *Managed) beginSetup(path string) (*setupRun, *paths, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.phase == setupClosed:
		return nil, nil, newError(KindCanceled, "prepare voice recognition", m.closeCtx.Err(), "transcriber closed")
	}
	if err := m.setupFailures[path]; err != nil {
		delete(m.setupFailures, path)
		return nil, nil, err
	}
	if m.phase == setupReady {
		return nil, m.ready, nil
	}
	if m.failErr != nil && m.cfg.now().Before(m.failUntil) {
		return nil, nil, m.failErr
	}
	if m.phase == setupCold {
		run := &setupRun{
			done: make(chan struct{}), preparing: make(chan struct{}),
			notified: make(map[string]struct{}), pending: make(map[string]struct{}),
		}
		m.setup = run
		m.transitionLocked(setupRunning)
		go m.runSetup(run)
	}
	return m.setup, nil, nil
}

func (m *Managed) notifyPreparing(run *setupRun, req Request) {
	select {
	case <-run.preparing:
	default:
		return
	}
	m.mu.Lock()
	_, already := run.notified[req.Path]
	first := !already && len(run.notified) < maxPendingVoices
	if first {
		run.notified[req.Path] = struct{}{}
	}
	m.mu.Unlock()
	if first {
		req.notify(Event{Kind: EventPreparing, CacheDir: m.cfg.CacheDir, DownloadBytes: run.bytes})
	}
}

func (m *Managed) setupResult(run *setupRun, path string) (*paths, error) {
	if run.err != nil {
		m.mu.Lock()
		if m.setupFailures[path] == run.err {
			delete(m.setupFailures, path)
		}
		m.mu.Unlock()
	}
	return run.paths, run.err
}

func (m *Managed) runSetup(run *setupRun) {
	ctx, cancel := context.WithCancelCause(m.closeCtx)
	defer cancel(nil)
	total := m.cfg.afterFunc(m.cfg.SetupTimeout, func() { cancel(errSetupTotal) })
	defer total.Stop()
	idle := m.cfg.inactivity(m.cfg.SetupIdleTimeout, func() { cancel(errSetupStalled) })
	defer idle.stop()

	p, err := m.install(ctx, run, idle.touch)
	if ctx.Err() != nil {
		m.logCleanup(p.close())
		p, err = nil, setupStopped(ctx, m.cfg)
	}
	m.finishSetup(run, p, err)
}

func (m *Managed) finishSetup(run *setupRun, p *paths, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil {
		m.ready = p
		m.integrityFails = 0
		m.failErr = nil
	} else {
		m.recordFailureLocked(err)
		for path := range run.pending {
			if len(m.setupFailures) >= maxPendingVoices {
				break
			}
			m.setupFailures[path] = err
		}
	}
	if m.phase != setupClosed {
		next := setupReady
		if err != nil {
			next = setupCold
		}
		m.transitionLocked(next)
	}
	run.paths, run.err = p, err
	m.setup = nil
	close(run.done)
}

func setupStopped(ctx context.Context, cfg ManagedConfig) error {
	const op = "prepare voice recognition"
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errSetupStalled):
		return newError(KindTimeout, op, cause, "setup made no progress for "+cfg.SetupIdleTimeout.String())
	case errors.Is(cause, errSetupTotal):
		return newError(KindTimeout, op, cause, "setup did not finish within "+cfg.SetupTimeout.String())
	}
	return ctxError(ctx, op)
}

func (m *Managed) recordFailureLocked(err error) {
	var e *Error
	if !errors.As(err, &e) {
		return
	}
	var wait time.Duration
	switch e.Kind {
	case KindIntegrity:
		m.integrityFails = min(m.integrityFails+1, maxBackoffDoublings+1)
		wait = backoff(m.cfg.IntegrityBackoff, m.integrityFails)
	case KindNativeLoad, KindUnsupported:
		wait = stickyFor
	default:
		return
	}
	m.failErr, m.failUntil = err, m.cfg.now().Add(wait)
	e.RetryAt = m.failUntil
}

const maxBackoffDoublings = 64

func backoff(base time.Duration, failures int) time.Duration {
	d := min(base, stickyFor)
	for i := 1; i < min(failures, maxBackoffDoublings) && d < stickyFor; i++ {
		d = min(d*2, stickyFor)
	}
	return d
}

// A callback already queued when data arrives must observe the new deadline.
type inactivityTimer struct {
	mu       sync.Mutex
	now      func() time.Time
	gap      time.Duration
	deadline time.Time
	timer    timer
	expire   func()
	stopped  bool
}

func (c ManagedConfig) inactivity(gap time.Duration, expire func()) *inactivityTimer {
	t := &inactivityTimer{now: c.now, gap: gap, deadline: c.now().Add(gap), expire: expire}
	t.mu.Lock()
	t.timer = c.afterFunc(gap, t.check)
	t.mu.Unlock()
	return t
}

func (t *inactivityTimer) touch() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.stopped {
		t.deadline = t.now().Add(t.gap)
	}
}

func (t *inactivityTimer) check() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return
	}
	if remaining := t.deadline.Sub(t.now()); remaining > 0 {
		t.timer.Reset(remaining)
		return
	}
	t.stopped = true
	t.expire()
}

func (t *inactivityTimer) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	t.timer.Stop()
}
