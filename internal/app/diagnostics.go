package app

import (
	"fmt"
	"io"
	"sync"
	"time"
)

type diagnostics struct {
	out   io.Writer
	now   func() time.Time
	mu    sync.Mutex
	next  map[string]time.Time
	ticks bool
}

func (d *diagnostics) event(message string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	fmt.Fprintln(d.out, message)
}

func (d *diagnostics) failure(category string) {
	d.limitedEvent(category + " failed")
}

func (d *diagnostics) limitedEvent(message string) {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.next == nil {
		d.next = make(map[string]time.Time)
	}
	if !now.Before(d.next[message]) {
		fmt.Fprintln(d.out, message)
		d.next[message] = now.Add(snapshotInterval)
	}
}
