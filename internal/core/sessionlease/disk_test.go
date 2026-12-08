package sessionlease

import (
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
)

func TestRecordRoundTripAndCorruption(t *testing.T) {
	id := lease.Ident{Host: "host", Boot: "boot", PIDNS: "pid:[7]", PID: 42, Start: "100"}
	now := time.Unix(1_800_000_000, 0)
	data, err := encodeRecord(id, now)
	if err != nil {
		t.Fatal(err)
	}
	s, err := decodeRecord(data)
	if err != nil || s.State != Held || s.Owner != id || !s.ClaimedAt.Equal(now) {
		t.Fatalf("decoded record: %+v, %v", s, err)
	}
	if _, err := decodeRecord(data[:recordPrefix-1]); err == nil {
		t.Fatal("accepted an incomplete identity")
	}
	data[0] = byte(Available)
	if _, err := decodeRecord(data); err == nil {
		t.Fatal("accepted a persisted Available state")
	}
}
