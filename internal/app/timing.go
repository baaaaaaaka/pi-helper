package app

import (
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

func leaseTiming(seam *testseam.Seam) lease.Timing {
	t := lease.Production()
	if seam == nil {
		return t
	}
	if d := seam.Override("Takeover"); d > 0 {
		t = lease.Scaled(d)
	}
	if d := seam.Override("RefusalRecheck"); d > 0 && d < t.Stale {
		t.Poll = d
	}
	return t
}

func engineTiming(seam *testseam.Seam) (engine.Timing, float64) {
	t := engine.ProductionTiming()
	if seam == nil {
		return t, 0
	}
	if d := seam.FastInterval(); d > 0 {
		t = engine.FastTiming(d)
	}
	for name, target := range map[string]*time.Duration{
		"SilenceHint": &t.SilenceHint, "SilenceRepeat": &t.SilenceRepeat,
		"SilenceCancelHint": &t.SilenceCancelHint, "SilenceStuck": &t.SilenceStuck,
		"NativeQuietHint": &t.NativeQuietHint, "Maintenance": &t.Maintenance, "DuplicateFor": &t.DuplicateFor,
		"Heartbeat": &t.Heartbeat, "CapacityRetry": &t.CapacityRetry, "CapacityBackoff": &t.CapacityBackoff,
		"RetryStatus": &t.RetryStatus, "ParkAfter": &t.ParkAfter,
	} {
		if d := seam.Override(name); d > 0 {
			*target = d
		}
	}
	return t, seam.AccountReadRate()
}

// teamsPollIntervalTiming applies `pih teams run --interval d` (F-CLI-3):
// the control chat, the activity scan and recently active chats are read
// every d; the fastest tier never waits longer than d and the idle tiers
// never read more often than d.
func teamsPollIntervalTiming(t engine.Timing, d time.Duration) engine.Timing {
	d = max(d, t.Tick)
	t.Control, t.ScanInterval, t.Warm = d, d, d
	t.Hot = min(t.Hot, d)
	t.Cool, t.Cold = max(t.Cool, d), max(t.Cold, d)
	return t
}
