package engine

import (
	"context"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
)

type activityScan struct {
	mark, last, okAt time.Time
	failures         int
	waiting          bool
}

func (e *Engine) scanLoop(ctx context.Context) {
	now := e.now()
	mark := now.Add(-time.Minute)
	if !e.scanStart.IsZero() && e.scanStart.Before(mark) {
		mark = e.scanStart
	}
	scan := activityScan{mark: mark, last: now, okAt: now}
	timer := time.NewTimer(e.t.ScanInterval)
	defer timer.Stop()
	deadline := timer.C
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline:
		case <-e.scanWake:
		}
		timer.Stop()
		select {
		case <-e.scanWake:
		default:
		}
		started := e.tickStart("activity")
		wait := e.scanTick(ctx, &scan)
		e.tickEnd("activity", &started)
		deadline = nil
		if wait > 0 {
			timer.Reset(wait)
			deadline = timer.C
		}
	}
}

func (e *Engine) scanTick(ctx context.Context, scan *activityScan) time.Duration {
	if e.stopping.Load() || ctx.Err() != nil {
		return 0
	}
	e.mu.Lock()
	ready := e.controlReadLocked()
	e.mu.Unlock()
	if !ready {
		e.resumeChatReads()
		scan.waiting = false
		return 0 // The first control read will wake the scan.
	}
	now := e.now()
	if until := e.gate(e.gRead); now.Before(until) {
		scan.waiting = false
		return until.Sub(now)
	}
	every := e.scanEvery(now)
	first := e.scanFirst.Load()
	if due := scan.last.Add(every); !first && now.Before(due) {
		return due.Sub(now)
	}
	if first && !scan.waiting {
		e.readTokens.borrow() // One read serves every chat after the gate opens.
	} else if ok, wait := e.readTokens.take(); !ok {
		scan.waiting = true
		e.scanFirst.Store(true)
		return max(wait, e.t.Tick)
	}
	scan.waiting = false
	scan.last = now
	acts, err := e.scanner.ScanActivity(ctx, scan.mark.Add(-scanOverlap))
	e.count(func(s *engineStats) { s.reads++; s.read(err, e.now()) })
	if ctx.Err() != nil {
		return 0
	}
	if err != nil {
		return e.scanFailed(scan, err, every)
	}
	scan.failures = 0
	scan.okAt = e.now()
	e.scanWorks()
	var woke bool
	scan.mark, woke = e.markScanned(acts, scan.mark, now)
	e.resumeChatReads()
	if woke {
		e.wakeReader()
	}
	return max(e.t.Tick, now.Add(every).Sub(e.now()))
}

func (e *Engine) resumeChatReads() {
	if e.scanFirst.Swap(false) {
		e.wakeReader()
	}
}

func (e *Engine) scanFailed(scan *activityScan, err error, every time.Duration) time.Duration {
	e.reportRead("Teams activity scan failed")
	if th, ok := channel.AsThrottled(err); ok {
		until := e.now().Add(e.retryAfter(th))
		if th.Scope == channel.ScopeChat {
			e.setGate(e.gRead, until, "activity scan throttled")
			e.scanFirst.Store(true)
		} else {
			e.readThrottled(scan.last, until, "activity scan throttled")
		}
		return max(e.t.Tick, until.Sub(e.now()))
	}
	e.resumeChatReads()
	scan.failures++
	if scan.failures <= 3 || scan.failures%100 == 0 {
		e.logf("activity scan failed (%d in a row): %v", scan.failures, err)
	}
	if blind := e.now().Sub(scan.okAt); blind >= e.scanBlindAfter() {
		e.scanFallback(blind)
	}
	return max(e.t.Tick, scan.last.Add(every).Sub(e.now()))
}
