package engine

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestS2APublishHistoryUsesRelocatedSource(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	old := filepath.Join(t.TempDir(), "old.jsonl")
	path := filepath.Join(t.TempDir(), "new.jsonl")
	thread := base64.RawURLEncoding.EncodeToString([]byte(old + "\x00session-id"))
	var conv int64
	if err := e.update(func(tx *store.Tx) (err error) {
		conv, err = sweepConversation(tx, "work")
		if err != nil {
			return err
		}
		src, err := tx.UpsertSource(store.TranscriptSource{Path: old, ThreadID: thread, ConvID: conv, State: store.SrcTracking})
		if err != nil {
			return err
		}
		return tx.RelocateSource(src, old, path)
	}); err != nil {
		t.Fatal(err)
	}
	if got, ok := e.cliSource(conv, thread); !ok || got.Path != path {
		t.Fatalf("relocated source = %+v, found=%v", got, ok)
	}
}

func TestS2AImportReadsAgainAfterTemporaryDatabaseError(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte("history\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := e.update(func(tx *store.Tx) (err error) {
		conv, err := sweepConversation(tx, "work")
		if err != nil {
			return err
		}
		id, err = e.queueImport(tx, importJob{Conv: conv, Kind: importSync, Thread: "thread", Path: path})
		e.importQueued(conv)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", e.st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("ALTER TABLE import_jobs RENAME TO inaccessible"); err != nil {
		t.Fatal(err)
	}
	e.importApply(t.Context())
	if _, err := db.Exec("ALTER TABLE inaccessible RENAME TO import_jobs"); err != nil {
		t.Fatal(err)
	}
	if err := e.mirrorInit(); err != nil {
		t.Fatal(err)
	}
	next := e.now().Add(e.t.Discovery)
	e.now = func() time.Time { return next }
	e.importApply(t.Context())
	if err := e.st.Read(func(tx *store.Tx) error {
		job, ok, err := tx.ImportJob(id)
		if err == nil && (!ok || !job.Applied) {
			t.Errorf("import was not retried: %+v, found=%v", job, ok)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestS2APiForkLetsHostSelectLastCompletedInteraction(t *testing.T) {
	t.Parallel()
	e, fake := sweepEngine(t)
	ag := &s2aForkAgent{fakeAgent: fake}
	e.ag = ag
	thread := base64.RawURLEncoding.EncodeToString([]byte(filepath.Join(t.TempDir(), "parent.jsonl") + "\x00parent"))
	var conv int64
	if err := e.update(func(tx *store.Tx) (err error) {
		conv, err = sweepConversation(tx, "parent")
		if err != nil {
			return err
		}
		turn, err := sweepTurn(tx, conv, "request")
		if err != nil {
			return err
		}
		if err := tx.MarkStarting(turn.ID, thread); err != nil {
			return err
		}
		if err := tx.MarkRunning(turn.ID, "old-teams-run", true); err != nil {
			return err
		}
		return tx.FinishTurn(turn.ID, store.TurnCompleted, "", nil)
	}); err != nil {
		t.Fatal(err)
	}
	e.cmdFork(t.Context(), cmdJob{}, &convState{id: conv, threadID: thread, running: &runState{}})
	if !ag.called || ag.cutoff != "" {
		t.Fatalf("Pi host fork called=%v pinned to %q", ag.called, ag.cutoff)
	}
}

type s2aForkAgent struct {
	*fakeAgent
	cutoff string
	called bool
}

func (a *s2aForkAgent) ForkForCommand(_ context.Context, _, cutoff, _, _ string) (Forked, error) {
	a.called, a.cutoff = true, cutoff
	return Forked{}, errors.New("stop after recording the Pi fork request")
}

func TestS2ASnapshotInventoryRechecksConcurrentFork(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	e.cfg.FilesDir, e.cfg.SessionsDir = t.TempDir(), t.TempDir()
	if err := e.mirrorInit(); err != nil {
		t.Fatal(err)
	}
	dir := e.forkDir()
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "snapshot.jsonl")
	e.sweepForkDirectory(func(dir string) ([]os.DirEntry, error) {
		e.imp.forking.Add(1)
		if err := os.WriteFile(path, []byte("unregistered snapshot"), 0600); err != nil {
			return nil, err
		}
		return os.ReadDir(dir)
	})
	e.imp.forking.Add(-1)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("snapshot removed before its job registered: %v", err)
	}
}
