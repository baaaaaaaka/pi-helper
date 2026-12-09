package engine

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// importPath finds the rollout of a job.
func (e *Engine) importPath(j importJob) string {
	if j.Path != "" {
		return j.Path
	}
	if target, ok := transcript.ParsePiThreadID(j.Thread); ok {
		return target.Path
	}
	srcs, err := e.st.Sources()
	if err != nil {
		return ""
	}
	path := ""
	for _, s := range srcs {
		if s.ThreadID != j.Thread {
			continue
		}
		if s.ConvID == j.Conv {
			return s.Path
		}
		path = s.Path
	}
	return path
}

// importApplyOne applies one job: false to retry it later.
func (e *Engine) importApplyOne(j importJob) bool {
	path := e.importPath(j)
	if path == "" {
		return false
	}
	info, err := e.statFile(path)
	if err != nil {
		return false
	}
	var header string
	if _, pi := transcript.ParsePiThreadID(j.Thread); pi {
		meta, err := transcript.ReadMeta(path)
		if err != nil {
			e.logf("import %d: %v", j.ID, err)
			return false
		}
		header = meta.HeaderID
	}
	var src store.TranscriptSource
	var job importJob
	err = e.update(func(tx *store.Tx) error {
		var err error
		src, job, err = e.applyImportJob(tx, j.ID, path, info, header)
		return err
	})
	if err != nil {
		e.logf("import %d: %v", j.ID, err)
		return false
	}
	if src.ID != 0 {
		e.installMirrorImport(src, job)
		e.wakeSender()
	}
	return true
}

func (e *Engine) applyImportJob(tx *store.Tx, id int64, path string, info transcript.FileInfo, header string) (store.TranscriptSource, importJob, error) {
	job, ok, err := tx.ImportJob(id)
	if err != nil || !ok || job.Applied {
		return store.TranscriptSource{}, job, err
	}
	c, ok, err := tx.Conversation(job.Conv)
	if err != nil {
		return store.TranscriptSource{}, job, err
	}
	if !ok || c.State == store.ConvClosed {
		return store.TranscriptSource{}, job, tx.DeleteImportJob(job.ID)
	}
	if header != "" {
		if err := bindPiImport(tx, &job, header); err != nil {
			return store.TranscriptSource{}, job, err
		}
	}
	src, err := prepareImportSource(tx, job, path, info)
	if err != nil {
		return store.TranscriptSource{}, job, err
	}
	job.Applied, job.Src, job.Until = true, src.ID, info.Size
	if src.Offset >= job.Until {
		done, err := e.importFinish(tx, &job)
		if err != nil {
			return src, job, err
		}
		if done {
			return src, job, tx.DeleteImportJob(job.ID)
		}
	}
	return src, job, tx.SetImportJob(job)
}

// A Pi fork snapshot contains the child's header. Older queued jobs still
// name the parent, so use the binding that the fork transaction created.
func bindPiImport(tx *store.Tx, job *importJob, header string) error {
	if job.Kind == importFork {
		child, _, err := tx.Thread(job.Conv)
		if err != nil {
			return err
		}
		job.Thread = child.ThreadID
	}
	id, ok := transcript.ParsePiThreadID(job.Thread)
	if !ok || id.HeaderID != header {
		return fmt.Errorf("unexpected Pi session header %q", header)
	}
	return nil
}

func prepareImportSource(tx *store.Tx, job importJob, path string, info transcript.FileInfo) (store.TranscriptSource, error) {
	cur, ok, err := tx.Source(path)
	if err != nil {
		return store.TranscriptSource{}, err
	}
	thread := job.Thread
	if thread == "" {
		thread = cur.ThreadID
	}
	row := store.TranscriptSource{Path: path, ThreadID: thread, ConvID: job.Conv, State: store.SrcTracking,
		Size: info.Size, MTime: ms(info.MTime), Inode: info.Inode}
	if ok && !job.Rewind {
		// Mirror compares the last observed file metadata with the current file.
		row.Size, row.MTime, row.Inode = cur.Size, cur.MTime, cur.Inode
	}
	id, err := tx.UpsertSource(row)
	if err != nil {
		return store.TranscriptSource{}, err
	}
	if job.Rewind {
		if err := rewindImportSource(tx, job, id); err != nil {
			return store.TranscriptSource{}, err
		}
	}
	src, _, err := tx.SourceByID(id)
	if err != nil {
		return store.TranscriptSource{}, err
	}
	return src, tx.SetMeta(mirrorNSKey(id), job.NS)
}

func rewindImportSource(tx *store.Tx, job importJob, id int64) error {
	if err := tx.RewindSource(id, job.Conv, store.SrcTracking); err != nil {
		return err
	}
	if err := tx.DeleteMeta(realignKey(id)); err != nil {
		return err
	}
	if job.Kind == importFull && !job.KeepTeams {
		return tx.ApproveMirrorRecovery(job.Conv)
	}
	return nil
}

func (e *Engine) installMirrorImport(src store.TranscriptSource, job importJob) {
	e.mirror.mu.Lock()
	defer e.mirror.mu.Unlock()
	old := e.mirror.files[src.Path]
	if old != nil && !job.Rewind && old.src.ConvID == job.Conv && old.src.ID == src.ID {
		old.ns = job.NS
		old.historyEnd, old.historyKind = job.Until, job.Kind
		e.mirror.scheduleSoonLocked(old, time.Time{})
		return
	}
	f := &mirrorFile{src: src, info: transcript.FileInfo{Size: src.Size, MTime: fromMS(src.MTime), Inode: src.Inode},
		ns: job.NS, catchUpEnd: job.Until, catchUpSet: true, historyEnd: job.Until, historyKind: job.Kind}
	if job.KeepTeams {
		f.keepTeams = job.Until
	}
	if old != nil && old.src.ConvID == job.Conv {
		// The same chat: what its history check proved stays proven.
		f.held, f.proven = old.held, old.proven
		f.catchUpEnd = max(f.catchUpEnd, old.catchUpEnd)
	}
	f.tracker = e.mirrorTracker(f)
	if old != nil {
		e.setMirrorBlocked(old, false)
	}
	e.mirror.addFileLocked(f)
}

// mirrorTracker is a tracker for f at its persisted cursor.
func (e *Engine) mirrorTracker(f *mirrorFile) *transcript.Tracker {
	t := e.newMirrorTracker(f, func(client, turn string) bool {
		return e.mirrorSkip(f, client, turn)
	})
	e.restoreInfo(f, t)
	if f.proof.AnchorEnd == f.src.Offset {
		if err := t.SetPiProof(f.src.Path, f.proof.Device, f.src.Inode, f.proof.Anchor); err != nil {
			e.logf("Pi mirror checkpoint %s: %v", filepath.Base(f.src.Path), err)
		}
	}
	if f.keepTeams > 0 {
		t.KeepTeams(f.keepTeams)
	}
	return t
}

// importRestore restores what a job set on a source's mirror file (its
// key namespace, the kept helper turns) when the file is tracked again
// (mirrorInit, track).
func (e *Engine) importRestore(f *mirrorFile) {
	if f.src.ID == 0 {
		return
	}
	if ns, _, err := e.st.Meta(mirrorNSKey(f.src.ID)); err == nil {
		f.ns = ns
	} else {
		e.logf("mirror namespace: %v", err)
	}
	e.restoreMirrorImport(f)
}

func (e *Engine) restoreMirrorImport(f *mirrorFile) {
	if !e.importIndexed(f.src.ConvID) {
		return
	}
	j, ok, err := e.st.ImportJobForConv(f.src.ConvID)
	if err != nil || !ok || !j.Applied || j.Src != f.src.ID {
		return
	}
	if j.KeepTeams {
		f.keepTeams = j.Until
		if f.tracker != nil {
			f.tracker.KeepTeams(j.Until)
		}
	}
	f.catchUpEnd = max(f.catchUpEnd, j.Until)
	f.historyEnd = j.Until
	f.historyKind = j.Kind
}

// importProgress records a mirror pass of f in its job (mirrorRead's
// transaction, after the cursor moved): the job finishes once the cursor
// reached the file end it recorded.
