package engine

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const quietBindings = 10_000

type quietActivity struct {
	scans int
	items []channel.ChatActivity
}

func (q *quietActivity) ScanActivity(context.Context, time.Time) ([]channel.ChatActivity, error) {
	q.scans++
	return q.items, nil
}

func quietReadEngine(now *time.Time) (*Engine, *quietActivity) {
	e := priorityEngine()
	scan := &quietActivity{}
	e.scanner = scan
	e.log = io.Discard
	e.cfg.Readers, e.cfg.ReadRate = 4, 4
	e.now = func() time.Time { return *now }
	e.readTokens = newPacer(e.cfg.ReadRate, e.t.PaceIncrease, e.now)
	for id := int64(1); id <= quietBindings; id++ {
		e.addConv(id, &convState{nextRead: scanOnlyRead(), id: id})
	}
	e.initReadSchedule()
	return e, scan
}

func TestQuietBindingsReadOnlyOnActivity(t *testing.T) {
	t.Parallel()
	now := time.Unix(10_000, 0)
	e, source := quietReadEngine(&now)
	scan := activityScan{last: now, okAt: now}
	jobs := make(chan int64, e.cfg.Readers)
	for range time.Minute / e.t.ScanInterval {
		now = now.Add(e.t.ScanInterval)
		if wait := e.scanTick(t.Context(), &scan); wait != e.t.ScanInterval {
			t.Fatal("unexpected scan deadline", wait)
		}
		if wait, ok := e.dispatchReads(t.Context(), jobs); !ok || wait != 0 || len(jobs) != 0 {
			t.Fatalf("quiet receiver wait=%s, jobs=%d", wait, len(jobs))
		}
	}
	if source.scans != 12 {
		t.Fatalf("account scan count %d, want 12", source.scans)
	}
	now = now.Add(e.t.ScanInterval)
	source.items = []channel.ChatActivity{{Chat: "chat-10000", LastID: "new", Last: now}}
	e.scanTick(t.Context(), &scan)
	e.dispatchReads(t.Context(), jobs)
	if len(jobs) != 1 || <-jobs != quietBindings {
		t.Fatal("the scan must queue only the chat with new activity")
	}
}

func TestQuietBindingsUseBudgetDuringScanOutage(t *testing.T) {
	t.Parallel()
	now := time.Unix(10_000, 0)
	e, _ := quietReadEngine(&now)
	e.scanFallback(e.scanBlindAfter())
	if want := time.Duration(2*quietBindings/4) * time.Second; e.scanBlind != want {
		t.Fatalf("fallback interval %s, want %s", e.scanBlind, want)
	}
	wait := e.untilNextRead(now)
	if wait <= 0 || wait >= e.scanBlind {
		t.Fatal("fallback has no staggered deadline", wait)
	}
	e.scanWorks()
	if !e.scanOnlyLocked(e.convs[1], now) {
		t.Fatal("a successful scan did not restore the scan-only policy")
	}
}

func TestEmptyStartupDefersOnlyQuietStreams(t *testing.T) {
	t.Parallel()
	now := time.Unix(10_000, 0)
	confirmed := now.Add(-time.Hour)
	e := priorityEngine()
	e.now = func() time.Time { return now }
	st, err := store.Open(filepath.Join(t.TempDir(), "core.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	e.st = st
	empty := e.addConv(1, &convState{seeded: true, lastActivity: confirmed, nextRead: now})
	history := e.addConv(2, &convState{seeded: true, cursor: "last", lastActivity: confirmed, nextRead: now})
	hot := e.addConv(3, &convState{seeded: true, lastActivity: confirmed, lastUser: now, nextRead: now})
	recovery := e.addConv(4, &convState{seeded: true, lastActivity: confirmed, nextRead: now})

	if err := e.deferEmptyStartupReads([]store.Turn{{ConvID: recovery.id}}); err != nil {
		t.Fatal(err)
	}
	if !empty.nextRead.Equal(scanOnlyRead()) || !e.scanStart.Equal(confirmed) {
		t.Fatalf("startup deadline=%s, scan start=%s", empty.nextRead, e.scanStart)
	}
	for _, cs := range []*convState{history, hot, recovery} {
		if !cs.nextRead.Equal(now) {
			t.Fatalf("chat %d lost its startup read", cs.id)
		}
	}
}

func TestChatWithHistoryKeepsDirectReadWithoutActivityPreview(t *testing.T) {
	t.Parallel()
	now := time.Unix(10_000, 0)
	e := priorityEngine()
	e.now = func() time.Time { return now }
	parent := e.addConv(1, &convState{seeded: true, cursor: "parent history", lastUser: now.Add(-3 * time.Minute)})
	child := e.addConv(2, &convState{seeded: true, cursor: "child history", forkParent: parent.id})
	parked := e.addConv(3, &convState{seeded: true, cursor: "parked history", state: store.ConvParked})

	for _, cs := range []*convState{parent, child, parked} {
		if e.scanOnlyLocked(cs, now) {
			t.Fatalf("chat %d with a receive cursor lost direct polling", cs.id)
		}
		cs.nextRead = e.nextReadLocked(cs, now, now, false)
	}
	e.initReadSchedule()
	now = now.Add(e.t.Cold)
	ids, _ := e.readDispatchBatch(now)
	if len(ids) != 1 || ids[0] != parent.id {
		t.Fatalf("first due chat = %v, want parent %d", ids, parent.id)
	}
	ids, _ = e.readDispatchBatch(now)
	if len(ids) != 1 || ids[0] != child.id {
		t.Fatalf("second due chat = %v, want child %d", ids, child.id)
	}
	if ids, _ := e.readDispatchBatch(now); len(ids) != 0 {
		t.Fatalf("unexpected due chat after parent and child: %v", ids)
	}
}

func TestHistorySafetyReadsUseHalfTheAccountRate(t *testing.T) {
	t.Parallel()
	now := time.Unix(10_000, 0)
	e, _ := quietReadEngine(&now)
	for _, cs := range e.convs {
		cs.cursor, cs.nextRead = "history", now
		e.indexReadLocked(cs)
	}
	ids, _ := e.readDispatchBatch(now)
	if len(ids) != 1 {
		t.Fatalf("due chats = %v, want one", ids)
	}
	chosen := e.convs[ids[0]]
	want := now.Add(time.Duration(2*quietBindings/4) * time.Second)
	if next := e.nextReadLocked(chosen, now, now, true); !next.Equal(want) {
		t.Fatalf("next safety read at %s, want %s", next.Sub(now), want.Sub(now))
	}
}

func BenchmarkQuietBindingsDispatch(b *testing.B) {
	now := time.Unix(10_000, 0)
	e, _ := quietReadEngine(&now)
	jobs := make(chan int64, e.cfg.Readers)
	ctx := b.Context()
	for b.Loop() {
		if wait, ok := e.dispatchReads(ctx, jobs); !ok || wait != 0 {
			b.Fatal(wait, ok)
		}
	}
}
