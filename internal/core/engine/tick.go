package engine

import (
	"context"
	"runtime"
	"runtime/trace"
	"time"
)

type TickSample struct {
	Started time.Time
	Wall    time.Duration
	CPU     time.Duration // -1 when the thread clock is unavailable.
	Thread  int
}

type Tick struct {
	started time.Time
	cpu     time.Duration
	thread  int
	region  *trace.Region
}

// StartTick pins only a diagnostic tick so its two CPU readings use the
// same OS thread. Work handed to other goroutines has its own tick.
func StartTick(loop string) Tick {
	runtime.LockOSThread()
	thread, cpu := threadCPU()
	t := Tick{started: time.Now(), cpu: cpu, thread: thread}
	if trace.IsEnabled() {
		t.region = trace.StartRegion(context.Background(), loop)
	}
	return t
}

func (t *Tick) Stop() TickSample {
	if t.started.IsZero() {
		return TickSample{}
	}
	if t.region != nil {
		t.region.End()
	}
	wall := time.Since(t.started)
	_, end := threadCPU()
	cpu := time.Duration(-1)
	if t.cpu >= 0 && end >= t.cpu {
		cpu = end - t.cpu
	}
	sample := TickSample{Started: t.started, Wall: wall, CPU: cpu, Thread: t.thread}
	*t = Tick{}
	runtime.UnlockOSThread()
	return sample
}

func (e *Engine) tickStart(loop string) Tick {
	if e.cfg.ObserveTick == nil {
		return Tick{}
	}
	return StartTick(loop)
}

func (e *Engine) tickEnd(loop string, t *Tick) {
	if sample := t.Stop(); !sample.Started.IsZero() {
		e.cfg.ObserveTick(loop, sample)
	}
}
