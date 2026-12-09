package app

import (
	"bytes"
	"testing"
	"time"
)

func TestReadDiagnosticsLimitEachCategory(t *testing.T) {
	now := time.Unix(100, 0)
	var out bytes.Buffer
	log := diagnostics{out: &out, now: func() time.Time { return now }}
	const read, scan = "Teams chat read failed", "Teams activity scan failed"

	log.limitedEvent(read)
	now = now.Add(snapshotInterval / 2)
	log.limitedEvent(read)
	log.limitedEvent(scan)
	now = now.Add(snapshotInterval / 2)
	log.limitedEvent(read)
	log.limitedEvent(scan)

	if got, want := out.String(), read+"\n"+scan+"\n"+read+"\n"; got != want {
		t.Fatalf("diagnostics = %q, want %q", got, want)
	}
}
