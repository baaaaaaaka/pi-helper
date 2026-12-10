package engine

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestMirrorPollBoundsDueChecksAndTracksCatchUp(t *testing.T) {
	t.Parallel()
	const files = mirrorTickStats * 3
	now := time.Unix(1_000_000, 0)
	info := transcript.FileInfo{Size: 10, MTime: now.Add(-time.Hour), Inode: 1}
	m := &mirrorState{files: make(map[string]*mirrorFile)}
	e := &Engine{t: ProductionTiming(), now: func() time.Time { return now }, log: io.Discard,
		convs: make(map[int64]*convState), mirror: m}
	for id := int64(1); id <= files; id++ {
		name := fmt.Sprintf("/sessions/%d.jsonl", id)
		e.convs[id] = &convState{kind: store.KindWork, state: store.ConvActive}
		m.files[name] = &mirrorFile{src: store.TranscriptSource{Path: name, ConvID: id, Offset: info.Size, Inode: info.Inode},
			info: info, proof: store.MirrorCheckpoint{ReadEnd: info.Size, Window: []byte{1}}}
	}
	e.initMirrorSchedule()
	if !e.catchUpPending() {
		t.Fatal("startup checks must hold the catch-up announcement")
	}
	seen := make(map[string]bool)
	e.statFile = func(path string) (transcript.FileInfo, error) {
		if seen[path] {
			t.Fatalf("repeated stat of %s", path)
		}
		seen[path] = true
		return info, nil
	}
	for range files + 1 {
		before := len(seen)
		more := e.mirrorPoll(context.Background())
		if len(seen)-before > mirrorTickStats {
			t.Fatalf("one tick did %d stats", len(seen)-before)
		}
		if !more {
			break
		}
	}
	if len(seen) != files || e.catchUpPending() {
		t.Fatalf("checked %d/%d sources, catch-up pending %t", len(seen), files, e.catchUpPending())
	}
}
