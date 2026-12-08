package app

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"runtime/trace"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

func (d *diagnostics) tickStart(loop string) engine.Tick {
	if !d.ticks {
		return engine.Tick{}
	}
	return engine.StartTick(loop)
}

func (d *diagnostics) tickEnd(loop string, t *engine.Tick) {
	if sample := t.Stop(); !sample.Started.IsZero() {
		d.observeTick(loop, sample)
	}
}

func (d *diagnostics) observeTick(loop string, sample engine.TickSample) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fmt.Fprintf(d.out, "pih-perf-tick %s %d %d %d %d\n", loop, sample.Started.UnixNano(),
		sample.Wall.Nanoseconds(), sample.CPU.Nanoseconds(), sample.Thread)
}

func cpuProfile(path string) (func() error, error) {
	if path == "" {
		return func() error { return nil }, nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return func() error {
		pprof.StopCPUProfile()
		return errors.Join(f.Close(), allocationProfile(path+".alloc"))
	}, nil
}

func allocationProfile(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	runtime.GC()
	err = pprof.Lookup("allocs").WriteTo(f, 0)
	return errors.Join(err, f.Close())
}

func executionTrace(path string) (func() error, error) {
	if path == "" {
		return func() error { return nil }, nil
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if err := trace.Start(out); err != nil {
		return nil, errors.Join(err, out.Close())
	}
	return func() error {
		trace.Stop()
		return out.Close()
	}, nil
}
