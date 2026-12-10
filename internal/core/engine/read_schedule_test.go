package engine

import (
	"slices"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const scheduledReadFixture = 10_000

func scheduledReadEngine(now time.Time, size int) *Engine {
	e := priorityEngine()
	e.now = func() time.Time { return now }
	e.cfg.Readers = 8
	e.controlID = 1
	e.addConv(1, &convState{kind: store.KindControl, nextRead: now})
	for i := 2; i <= size; i++ {
		e.addConv(int64(i), &convState{nextRead: now.Add(-time.Duration(i%3) * time.Minute)})
	}
	return e
}

func TestIndexedReadOrderMatchesFullOrder(t *testing.T) {
	t.Parallel()
	now := time.Unix(10000, 0)
	ref, indexed := scheduledReadEngine(now, 48), scheduledReadEngine(now, 48)
	indexed.initReadSchedule()
	for _, e := range []*Engine{ref, indexed} {
		for _, id := range []int64{12, 18, 31} {
			cs := e.convs[id]
			cs.scanDue, cs.scanLive = true, uint64(id%2)
			cs.scanSince = now.Add(-time.Duration(id) * time.Second)
			e.indexReadLocked(cs)
		}
		for _, id := range []int64{3, 6, 9} {
			cs := e.convs[id]
			cs.lastUser = now.Add(-time.Minute)
			e.indexReadLocked(cs)
		}
		e.convs[5].state = store.ConvParked
		e.indexReadLocked(e.convs[5])
		e.liveRun = 2
	}
	ids, live := ref.orderReads(now)
	got, gotLive := indexed.orderReads(now)
	if !slices.Equal(got, ids[:indexed.cfg.Readers]) || !slices.Equal(gotLive, live[:indexed.cfg.Readers]) {
		t.Fatalf("indexed %v %v, full prefix %v %v", got, gotLive, ids[:indexed.cfg.Readers], live[:indexed.cfg.Readers])
	}
	for _, id := range got {
		cs := indexed.convs[id]
		cs.nextRead = now.Add(time.Hour)
		cs.reading, cs.scanDue = false, false
		indexed.indexReadLocked(cs)
	}
	later, _ := indexed.orderReads(now.Add(time.Minute))
	for _, id := range later {
		if slices.Contains(got, id) || id == 5 {
			t.Fatalf("unexpected reschedule of %d", id)
		}
	}
}

func BenchmarkReadDispatchAtScale(b *testing.B) {
	now := time.Unix(10000, 0)
	b.Run("full-sort", func(b *testing.B) {
		e := scheduledReadEngine(now, scheduledReadFixture)
		benchReadDispatch(b, e, now)
	})
	b.Run("indexed", func(b *testing.B) {
		e := scheduledReadEngine(now, scheduledReadFixture)
		e.initReadSchedule()
		benchReadDispatch(b, e, now)
	})
}

func benchReadDispatch(b *testing.B, e *Engine, now time.Time) {
	b.Helper()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ids, _ := e.orderReads(now)
		for _, id := range ids {
			cs := e.convs[id]
			cs.reading = false
			e.indexReadLocked(cs)
		}
	}
}
