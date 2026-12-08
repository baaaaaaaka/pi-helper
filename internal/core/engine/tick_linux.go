package engine

import (
	"time"

	"golang.org/x/sys/unix"
)

func threadCPU() (int, time.Duration) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts); err != nil {
		return unix.Gettid(), -1
	}
	return unix.Gettid(), time.Duration(ts.Nano())
}
