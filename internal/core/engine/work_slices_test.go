package engine

import (
	"context"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestChatReadSliceCarriesDueReads(t *testing.T) {
	now := time.Unix(1000, 0)
	e, _ := quietReadEngine(&now)
	jobs := make(chan int64, e.cfg.Readers)
	e.markScanned([]channel.ChatActivity{
		{Chat: "chat-1", LastID: "one", Last: now},
		{Chat: "chat-2", LastID: "two", Last: now},
	}, now, now)
	wait, ok := e.dispatchReads(t.Context(), jobs)
	if !ok || len(jobs) != 1 || wait != e.chatReadSpacing() {
		t.Fatalf("first dispatch: jobs=%d wait=%s ok=%t", len(jobs), wait, ok)
	}
	first := <-jobs
	if wait, _ := e.dispatchReads(t.Context(), jobs); len(jobs) != 0 || wait != e.chatReadSpacing() {
		t.Fatalf("wake bypassed spacing: jobs=%d wait=%s", len(jobs), wait)
	}
	now = now.Add(wait)
	if _, ok := e.dispatchReads(t.Context(), jobs); !ok || len(jobs) != 1 || <-jobs == first {
		t.Fatal("next slice did not dispatch the deferred read")
	}
}

func TestCapacityWakeTracksChanges(t *testing.T) {
	now := time.Unix(1000, 0)
	e, _ := quietReadEngine(&now)
	one, two := e.convs[1], e.convs[2]
	e.setCapWakeLocked(one, now.Add(time.Second))
	e.setCapWakeLocked(two, now.Add(2*time.Second))
	e.setCapWakeLocked(one, now.Add(3*time.Second))
	if got := e.nextCapWake(); !got.Equal(now.Add(2 * time.Second)) {
		t.Fatal("earliest retry:", got)
	}
	e.setCapWakeLocked(two, time.Time{})
	now = now.Add(4 * time.Second)
	if got := e.nextCapWake(); !got.IsZero() || len(e.capWaiting) != 0 {
		t.Fatalf("expired retry retained: next=%s, waiting=%d", got, len(e.capWaiting))
	}
}

func TestMirrorWorkBudgetCarriesDueSources(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	e := &Engine{
		now:    func() time.Time { return now },
		t:      ProductionTiming(),
		convs:  map[int64]*convState{1: {kind: store.KindWork, state: store.ConvActive}},
		mirror: &mirrorState{files: make(map[string]*mirrorFile)},
	}
	info := transcript.FileInfo{Size: 1, MTime: now.Add(-time.Hour)}
	for _, path := range []string{"/first", "/second"} {
		e.mirror.files[path] = &mirrorFile{
			src:  store.TranscriptSource{Path: path, ConvID: 1, Offset: info.Size},
			info: info, proof: store.MirrorCheckpoint{ReadEnd: info.Size, Window: []byte{1}},
		}
	}
	checks := 0
	e.statFile = func(string) (transcript.FileInfo, error) {
		now = now.Add(mirrorTickWork)
		checks++
		return info, nil
	}
	if more := e.mirrorPoll(context.Background()); !more || checks != 1 {
		t.Fatalf("first slice: checks=%d more=%t", checks, more)
	}
	now = now.Add(mirrorSliceDelay)
	if more := e.mirrorPoll(context.Background()); more || checks != 2 {
		t.Fatalf("second slice: checks=%d more=%t", checks, more)
	}
}

func TestSenderWakeBeforeWriteToken(t *testing.T) {
	now := time.Unix(1000, 0)
	e := &Engine{now: func() time.Time { return now }, t: ProductionTiming()}
	e.writeTokens = newPacer(4, e.t.PaceIncrease, e.now)
	for range 4 {
		if ok, _ := e.takeWrite(); !ok {
			t.Fatal("initial write token unavailable")
		}
	}
	if ok, wait := e.takeWrite(); ok || wait != 250*time.Millisecond {
		t.Fatalf("empty bucket: ok=%t wait=%s", ok, wait)
	}
	now = now.Add(100 * time.Millisecond)
	if wait := e.sendPass(t.Context(), nil); wait != 150*time.Millisecond {
		t.Fatalf("early sender wake: wait=%s", wait)
	}
	now = now.Add(150 * time.Millisecond)
	if ok, _ := e.takeWrite(); !ok {
		t.Fatal("write token unavailable at its deadline")
	}
}
