package app

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"time"
)

func (d *diagnostics) tickStart() time.Time {
	if !d.ticks {
		return time.Time{}
	}
	return time.Now()
}

func (d *diagnostics) tickEnd(loop string, started time.Time) {
	if !started.IsZero() {
		d.observeTick(loop, started, time.Since(started))
	}
}

func (d *diagnostics) observeTick(loop string, started time.Time, elapsed time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fmt.Fprintf(d.out, "pih-perf-tick %s %d %d\n", loop, started.UnixNano(), elapsed.Nanoseconds())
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
