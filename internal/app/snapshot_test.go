package app

import (
	"errors"
	"testing"
	"time"
)

func TestSnapshotWritesOnlyChangedContentAtBoundedRate(t *testing.T) {
	now := time.Unix(100, 0)
	var writes []Snapshot
	p := publisher{write: func(s Snapshot) error {
		writes = append(writes, s)
		return nil
	}}
	write := func(s Status) {
		t.Helper()
		if err := p.publish(now, s); err != nil {
			t.Fatal(err)
		}
	}
	write(Status{Mode: LocalOnly})
	now = now.Add(snapshotInterval)
	write(Status{Mode: LocalOnly})
	write(Status{Mode: Owner, Generation: 1})
	now = now.Add(snapshotInterval / 2)
	write(Status{Mode: Owner, Generation: 2})
	now = now.Add(snapshotInterval / 2)
	write(Status{Mode: Owner, Generation: 3})
	if len(writes) != 3 || writes[2].Generation != 3 || writes[2].WrittenAt != now {
		t.Fatalf("writes = %+v", writes)
	}
}

func TestSnapshotFailedPublicationDoesNotAdvanceWatermark(t *testing.T) {
	now := time.Unix(100, 0)
	broken := errors.New("write failed")
	p := publisher{write: func(Snapshot) error { return broken }}
	status := Status{Mode: LocalOnly}
	if err := p.publish(now, status); !errors.Is(err, broken) {
		t.Fatalf("publish = %v", err)
	}
	var written Snapshot
	p.write = func(s Snapshot) error { written = s; return nil }
	if err := p.publish(now, status); err != nil || written.Status != status {
		t.Fatalf("retry = %+v, %v", written, err)
	}
}

func BenchmarkUnchangedSnapshot(b *testing.B) {
	now := time.Unix(100, 0)
	status := Status{Mode: LocalOnly}
	p := publisher{last: Snapshot{Status: status, WrittenAt: now}, write: func(Snapshot) error {
		b.Fatal("unchanged snapshot was published")
		return nil
	}}
	for b.Loop() {
		if err := p.publish(now, status); err != nil {
			b.Fatal(err)
		}
	}
}
