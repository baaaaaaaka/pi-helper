package engine

import "time"

func (e *Engine) tickStart() time.Time {
	if e.cfg.ObserveTick == nil {
		return time.Time{}
	}
	return time.Now()
}

func (e *Engine) tickEnd(loop string, started time.Time) {
	if !started.IsZero() {
		e.cfg.ObserveTick(loop, started, time.Since(started))
	}
}
