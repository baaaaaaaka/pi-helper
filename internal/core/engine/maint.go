package engine

import (
	"context"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// gate returns until when an account-wide gate is closed.
func (e *Engine) gate(key string) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.gates[key]
}

// setGate closes an account-wide gate (persisted so a restart honours it).
func (e *Engine) setGate(key string, until time.Time, reason string) {
	e.mu.Lock()
	if e.gates == nil {
		e.gates = map[string]time.Time{}
	}
	if !until.After(e.gates[key]) {
		e.mu.Unlock()
		return
	}
	e.gates[key] = until
	e.mu.Unlock()
	if err := e.update(func(tx *store.Tx) error { return tx.SetGate(key, ms(until), reason) }); err != nil {
		e.logf("set gate %s: %v", key, err)
	}
}

func (e *Engine) loadGates() error {
	gs, err := e.st.Gates(ms(e.now()))
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.gates == nil {
		e.gates = map[string]time.Time{}
	}
	for _, g := range gs {
		e.gates[g.Key] = fromMS(g.Until)
		// A per-chat gate (migrated Retry-After) delays that chat's reads
		// and sends.
		for _, cs := range e.convs {
			if cs.chat != "" && g.Key == store.ChatGate(e.cfg.ChannelName, cs.chat) {
				until := fromMS(g.Until)
				if until.After(cs.nextRead) {
					cs.nextRead = until
					e.indexReadLocked(cs)
				}
				if last := until.Add(-e.t.ChatRate); last.After(cs.lastSend) {
					cs.lastSend = last
				}
			}
		}
	}
	return nil
}

func (e *Engine) maintenanceLoop(ctx context.Context) {
	now := e.now()
	nextBeat, nextSweep := now.Add(e.t.Heartbeat), now.Add(e.t.Maintenance)
	lastVacuum := now
	timer := time.NewTimer(min(e.t.Heartbeat, e.t.Maintenance))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		started := e.tickStart("maintenance")
		now := e.now()
		if !now.Before(nextBeat) {
			nextBeat = nextPeriodicAt(nextBeat, now, e.t.Heartbeat)
			if !e.leaseHeartbeat() {
				e.tickEnd("maintenance", &started)
				return
			}
		}
		if !now.Before(nextSweep) {
			nextSweep = nextPeriodicAt(nextSweep, now, e.t.Maintenance)
			e.maintenanceSweep(ctx, now, &lastVacuum)
		}
		e.tickEnd("maintenance", &started)
		now = e.now()
		timer.Reset(min(nextBeat.Sub(now), nextSweep.Sub(now)))
	}
}

func (e *Engine) leaseHeartbeat() bool {
	err := e.st.Heartbeat()
	if err == nil || (err == store.ErrDisabled && e.stopping.Load()) {
		return true
	}
	e.logf("heartbeat: %v", err)
	if isFence(err) {
		e.fail(err)
		return false
	}
	return true
}

func (e *Engine) maintenanceSweep(ctx context.Context, now time.Time, lastVacuum *time.Time) {
	e.maintainQuestions(ctx)
	e.ag.Maintain()
	e.remindQueued()
	e.retryCreating()
	e.announcePass()
	e.parkIdle()
	if now.Sub(*lastVacuum) > time.Hour {
		*lastVacuum = now
		if err := e.st.VacuumStep(vacuumPages); err != nil {
			e.logf("vacuum: %v", err)
		}
	}
}

// vacuumPages bounds one incremental vacuum (1 MiB at 4 KiB pages).
const vacuumPages = 256

// isFence: errors that end this process's ownership (fenced by a newer
// owner, never acquired, or the kill-switch file appeared).
func isFence(err error) bool {
	return err == store.ErrFenced || err == store.ErrNotAcquired || err == store.ErrDisabled
}

// parkIdle parks work chats that have been cold for ParkAfter: no reads
// until a local rollout change or `r <label>` wakes them.
func (e *Engine) parkIdle() {
	if e.t.ParkAfter <= 0 {
		return
	}
	now := e.now()
	e.mu.Lock()
	var ids []int64
	for id, cs := range e.convs {
		if cs.kind == store.KindWork && cs.state == store.ConvActive && !cs.autoParkOff && cs.running == nil && id != e.inboxID &&
			now.Sub(cs.lastActivity) > e.t.ParkAfter {
			ids = append(ids, id)
		}
	}
	e.mu.Unlock()
	for _, id := range ids {
		var parkedAt int64
		err := e.update(func(tx *store.Tx) error {
			parkedAt = 0
			// The candidate may have changed since the initial scan. Policy is
			// checked again by AutoPark in this same write transaction.
			e.mu.Lock()
			cs := e.convs[id]
			eligible := cs != nil && cs.state == store.ConvActive && cs.running == nil && !cs.reading && now.Sub(cs.lastActivity) > e.t.ParkAfter
			e.mu.Unlock()
			if !eligible {
				return nil
			}
			open, err := tx.OpenTurnsOf(id)
			if err != nil || len(open) > 0 {
				return err
			}
			pending, err := tx.ActiveOutbox(id)
			if err != nil || len(pending) > 0 {
				return err
			}
			did, err := tx.AutoPark(id)
			if err != nil || !did {
				return err
			}
			c, err := e.refresh(tx, id)
			if err != nil {
				return err
			}
			// F-WRK-5: the freeze notice of this park (annotations.go).
			parkedAt = c.ParkedAt
			return owesFreeze(tx, id, parkedAt)
		})
		if err != nil {
			e.logf("park %d: %v", id, err)
		} else if parkedAt != 0 {
			e.queueFreeze(id, parkedAt)
		}
	}
}
