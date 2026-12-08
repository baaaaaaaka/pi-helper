package engine

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// firstWalkFiles and firstWalkBudget bound a batch of the start-up walk
// per stat tick (B4, W1): classifying reads each rollout's first record,
// so a batch stops at whichever comes first, 128 rollouts or about 10 ms
// (a slow disk never makes one long tick). The budget covers the whole
// batch: classification stops at firstWalkClassify, which leaves the rest
// for the batch's store write (W1b).
const (
	firstWalkFiles    = 128
	firstWalkBudget   = 10 * time.Millisecond
	firstWalkClassify = firstWalkBudget / 2
)

func (e *Engine) discover(ctx context.Context) {
	if e.fixtureDiscovery != nil {
		e.fixtureDiscovery.find(ctx)
		return
	}
	e.discoverPi(ctx)
}

// consider handles the rollouts a walk found: new ones are classified
// (reading their first record once), grown baselined ones may be promoted;
// known and unchanged ones cost a map lookup.
func (e *Engine) consider(ctx context.Context, found []transcript.Found) {
	e.considerFor(ctx, found, 0)
}

// considerFor is consider whose classification stops once budget (0:
// none) has passed, after at least one rollout; the store write of what it
// classified follows. It returns how many it handled.
func (e *Engine) considerFor(ctx context.Context, found []transcript.Found, budget time.Duration) int {
	start := time.Now()
	var baseline []store.TranscriptSource
	done := 0
	for _, f := range found {
		if ctx.Err() != nil {
			return done
		}
		if budget > 0 && done > 0 && time.Since(start) >= budget {
			break
		}
		done++
		at, atStart := e.mirror.firstAt[f.Path]
		if atStart {
			// Not classified yet by the start-up walk: as of the start
			// (a fresh install baselines what existed then).
			f.Info = at
			delete(e.mirror.firstAt, f.Path)
		}
		e.mirror.mu.Lock()
		_, tracked := e.mirror.files[f.Path]
		state, known := e.mirror.known[f.Path]
		last, unreadable := e.mirror.unreadable[f.Path]
		e.mirror.mu.Unlock()
		if tracked || (unreadable && last == f.Info) {
			continue
		}
		if known && state != store.SrcBaseline {
			continue
		}
		if known && state == store.SrcBaseline {
			e.promoteBaseline(ctx, f, atStart)
			continue
		}
		if b, ok := e.newSession(ctx, f, atStart); ok {
			baseline = append(baseline, b)
		}
	}
	e.recordBaseline(baseline)
	return done
}

// recordBaseline records the baselined and ignored rollouts consider
// classified, in one transaction.
func (e *Engine) recordBaseline(baseline []store.TranscriptSource) {
	if len(baseline) == 0 {
		return
	}
	err := e.update(func(tx *store.Tx) error {
		_, err := tx.UpsertSources(baseline) // one prepared statement (W1b)
		return err
	})
	if err != nil {
		e.logf("mirror baseline: %v", err)
		return
	}
	e.mirror.mu.Lock()
	for _, b := range baseline {
		e.mirror.known[b.Path] = b.State
	}
	e.mirror.mu.Unlock()
}

// newSession decides what to do with a rollout seen for the first time. It
// returns a source row to record in bulk (baseline/ignored), or tracks the
// file itself.
func (e *Engine) newSession(ctx context.Context, f transcript.Found, atStart bool) (store.TranscriptSource, bool) {
	meta, err := e.readMeta(f.Path)
	if err != nil {
		// Being written, or not a session: read again once it changes.
		e.mirror.mu.Lock()
		e.mirror.unreadable[f.Path] = f.Info
		e.mirror.mu.Unlock()
		return store.TranscriptSource{}, false
	}
	e.mirror.mu.Lock()
	delete(e.mirror.unreadable, f.Path)
	if meta.Path != "" {
		f.Path = meta.Path
	}
	e.mirror.mu.Unlock()
	src := store.TranscriptSource{Path: f.Path, ThreadID: meta.ID, Size: f.Info.Size, MTime: ms(f.Info.MTime), Inode: f.Info.Inode}
	e.mu.Lock()
	conv, bound := e.byThread[meta.ID]
	delegated := e.delegThreads[meta.ID]
	e.mu.Unlock()
	catchUp := catchUpFrom(f.Info, e.discoveredAtStartup(f, meta, atStart))
	switch {
	case delegated, !bound && meta.Subagent():
		src.State = store.SrcIgnored
		return src, true
	case bound:
		return e.trackBoundSession(src, conv, catchUp)
	case e.imp.forking.Load() > 0:
		// The fork may finish binding this session before the next pass.
		return store.TranscriptSource{}, false
	case e.mirror.first && f.Info.MTime.Before(e.mirror.startedAt):
		src.State, src.Offset = store.SrcBaseline, f.Info.Size
		return src, true
	case !meta.Interactive():
		src.State = store.SrcIgnored
		return src, true
	}
	e.mirrorSession(ctx, src, meta, 0, catchUp)
	return store.TranscriptSource{}, false
}

func (e *Engine) discoveredAtStartup(f transcript.Found, meta transcript.SessionMeta, atStart bool) bool {
	if e.fixtureDiscovery != nil {
		return atStart || meta.Time.Before(e.mirror.startedAt)
	}
	// A path first seen after the initial inventory is new to this
	// process even when the file contains an older session.
	return e.mirror.firstPending && f.Info.MTime.Before(e.mirror.startedAt)
}

func (e *Engine) trackBoundSession(src store.TranscriptSource, conv, catchUp int64) (store.TranscriptSource, bool) {
	e.mu.Lock()
	cs := e.convs[conv]
	closed := cs != nil && ((cs.state == store.ConvClosed && !cs.transcriptOpen) || cs.kind == store.KindControl)
	forked := cs != nil && cs.forkParent != 0
	e.mu.Unlock()
	if closed {
		src.State = store.SrcIgnored
		return src, true
	}
	src.State, src.ConvID = store.SrcTracking, conv
	if forked && !isForkChild(e.st.Meta, conv) {
		// A converted fork may start with a copy already published in the parent chat.
		src.Offset = src.Size
	}
	e.track(src, catchUp)
	return store.TranscriptSource{}, false
}

// Keep the large baseline index free of time.Time's pointer so the GC can skip its values.
type baselineMetadata struct {
	size, mtime, inode, device int64
}

func baselineFromFile(info transcript.FileInfo) baselineMetadata {
	return baselineMetadata{size: info.Size, mtime: ms(info.MTime), inode: info.Inode, device: info.Device}
}

func (last baselineMetadata) unchanged(current transcript.FileInfo) bool {
	return last.size == current.Size && last.inode == current.Inode &&
		last.mtime == ms(current.MTime) && (last.device == 0 || last.device == current.Device)
}

// promoteBaseline starts mirroring a baselined rollout that grew: a person
// continued an old session.
func (e *Engine) promoteBaseline(ctx context.Context, f transcript.Found, atStart bool) {
	e.mirror.mu.Lock()
	last, seen := e.mirror.checked[f.Path]
	e.mirror.mu.Unlock()
	if seen && last.unchanged(f.Info) {
		return
	}
	stay := func() {
		e.mirror.mu.Lock()
		e.mirror.checked[f.Path] = baselineFromFile(f.Info)
		e.mirror.mu.Unlock()
	}
	var src store.TranscriptSource
	var ok bool
	if err := e.st.Read(func(tx *store.Tx) error {
		var err error
		src, ok, err = tx.Source(f.Path)
		return err
	}); err != nil {
		e.logf("mirror baseline lookup: %v", err)
		return
	}
	if !ok {
		return
	}
	if f.Info.Size <= src.Offset && f.Info.Inode == src.Inode {
		stay()
		return
	}
	meta, err := e.readMeta(f.Path)
	if err != nil {
		stay() // read again once it changes
		return
	}
	if meta.Subagent() || !meta.Interactive() {
		stay()
		return
	}
	e.mu.Lock()
	conv, bound := e.byThread[meta.ID]
	delegated := e.delegThreads[meta.ID]
	e.mu.Unlock()
	if delegated {
		stay()
		return
	}
	if bound {
		if !e.convOpen(conv) {
			stay()
			return
		}
		src.State, src.ConvID = store.SrcTracking, conv
		e.track(src, catchUpFrom(f.Info, atStart))
		return
	}
	if src.ThreadID != meta.ID {
		src.ThreadID, src.Offset, src.Line = meta.ID, 0, 0
	}
	e.mirrorSession(ctx, src, meta, src.Offset, catchUpFrom(f.Info, atStart))
}

// track records a tracking source and starts following it; catchUp is its
// catch-up end (catchingUp).
func (e *Engine) track(src store.TranscriptSource, catchUp int64) {
	err := e.update(func(tx *store.Tx) error {
		id, err := tx.UpsertSource(src)
		src.ID = id
		if err != nil {
			return err
		}
		cur, _, err := tx.SourceByID(id)
		src.Offset, src.Line = cur.Offset, cur.Line
		return err
	})
	if err != nil {
		e.logf("mirror track %s: %v", filepath.Base(src.Path), err)
		return
	}
	f := &mirrorFile{src: src, tracker: e.newMirrorTracker(src.ThreadID, src.Offset, src.Line, e.mirrorSkip),
		catchUpEnd: catchUp, catchUpSet: true}
	e.restoreInfo(f, f.tracker)
	e.importRestore(f) // import.go
	e.mirror.mu.Lock()
	e.mirror.addFileLocked(f)
	e.mirror.mu.Unlock()
}

// mirrorSession creates a work conversation for a local session and tracks
// its rollout from offset.
func (e *Engine) mirrorSession(ctx context.Context, src store.TranscriptSource, meta transcript.SessionMeta, offset, catchUp int64) {
	first := ""
	if offset == 0 {
		first = e.firstSessionPrompt(src.Path)
	}
	machine := e.machineLabel() // reads the store: not inside the transaction
	var id, bound int64
	var label string
	err := e.update(func(tx *store.Tx) error {
		// A history import (`continue`, import.go) may have bound the
		// thread meanwhile: track its rollout for that chat instead.
		var err error
		if bound, err = e.importBoundConv(tx, meta.ID); err != nil || bound != 0 {
			return err
		}
		label, err = e.nextLabel(tx)
		if err != nil {
			return err
		}
		// v0.1.20's title of a published local session: "💬 <machine> -
		// <first prompt>" (the directory's name without one); the
		// automatic title follows the thread name after an answer.
		id, err = tx.CreateConversation(store.NewConversation{Label: label, Kind: store.KindWork, Channel: e.cfg.ChannelName,
			Title: workTitle(machine, "", promptTitle(first), meta.Cwd), TitleSource: "auto"})
		if err != nil {
			return err
		}
		if err := tx.Bind(store.Thread{ConvID: id, ThreadID: meta.ID, Cwd: meta.Cwd}); err != nil {
			return err
		}
		src.ConvID, src.State = id, store.SrcTracking
		if src.ID, err = tx.UpsertSource(src); err != nil {
			return err
		}
		if err := tx.SetMeta(discoveredKey(id), discoveredPending); err != nil {
			return err
		}
		_, err = e.refresh(tx, id)
		return err
	})
	if err != nil {
		e.logf("mirror session %s: %v", meta.ID, err)
		return
	}
	if bound != 0 {
		src.ConvID, src.State = bound, store.SrcTracking
		e.track(src, catchUp)
		return
	}
	e.mu.Lock()
	if cs := e.convs[id]; cs != nil {
		cs.cwd, cs.threadID = meta.Cwd, meta.ID
	}
	e.byThread[meta.ID] = id
	e.mu.Unlock()
	e.mirror.mu.Lock()
	e.mirror.addFileLocked(&mirrorFile{src: src, tracker: e.newMirrorTracker(meta.ID, offset, src.Line, e.mirrorSkip),
		catchUpEnd: catchUp, catchUpSet: true})
	e.mirror.mu.Unlock()
	// The chat is created with the first record to mirror (mirrorRead).
	e.logf("mirroring local session %s as %s", meta.ID, label)
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	return clipText(s, n)
}
