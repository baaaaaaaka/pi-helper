package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestS2ARelocateSourceMovesQueuedImport(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	old := filepath.Join(t.TempDir(), "old.jsonl")
	newPath := filepath.Join(t.TempDir(), "new.jsonl")
	conv := newWork(t, s, "work")
	mustT(t, s.Update(func(tx *Tx) error {
		src, err := tx.UpsertSource(TranscriptSource{Path: old, ThreadID: "thread", ConvID: conv, State: SrcTracking})
		if err != nil {
			return err
		}
		if err := tx.SetImportJob(ImportJob{ID: 1, Conv: conv, Kind: "sync", Thread: "thread", Path: old}); err != nil {
			return err
		}
		if err := tx.RelocateSource(src, old, newPath); err != nil {
			return err
		}
		job, ok, err := tx.ImportJob(1)
		if err == nil && (!ok || job.Path != newPath) {
			t.Errorf("relocated import = %+v, found=%v", job, ok)
		}
		return err
	}))
}

func BenchmarkS2AIndexedMirrorOwner(b *testing.B) {
	for _, count := range []int{1, 100_000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			s := benchmarkEngineStore(b)
			err := s.Update(func(tx *Tx) error {
				_, err := tx.exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
INSERT INTO turns(conv_id,turn_key,state,codex_turn_id,queued_at,transcript_progress)
SELECT 1,'key-'||i,'completed','native-'||i,1,1 FROM n`, count)
				return err
			})
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, found, err := s.CodexTurnMode("native-1"); err != nil || !found {
					b.Fatalf("mirror owner found=%v err=%v", found, err)
				}
				if id, err := s.TranscriptProgressTurn("key-1", "obsolete-run"); err != nil || id != 1 {
					b.Fatalf("progress owner id=%d err=%v", id, err)
				}
			}
		})
	}
}
