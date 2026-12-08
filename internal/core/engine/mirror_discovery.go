package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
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

// startFirstWalk lists every rollout once at start (a stat each, cheap) and
// queues them newest first for classification. Their sizes and times are
// the ones at start: a fresh install baselines what existed then, and a
// session continued while the queue drains is promoted from that size.
func (e *Engine) startFirstWalk() {
	m := e.mirror
	found, err := transcript.Walk(e.cfg.SessionsDir)
	if err != nil {
		e.logf("mirror walk: %v", err)
	}
	slices.Reverse(found)
	m.firstFound, m.firstPending = found, true
	m.firstAt = make(map[string]transcript.FileInfo, len(found))
	for _, f := range found {
		m.firstAt[f.Path] = f.Info
	}
}

// discoverFirst classifies the next batch of the start-up walk (reading a
// rollout's first record is what costs). When it is done, the
// older-directory cycle starts and a fresh store is marked as initialised.
func (e *Engine) discoverFirst(ctx context.Context) {
	m := e.mirror
	if !m.firstPending {
		return
	}
	n := min(firstWalkFiles, len(m.firstFound))
	n = e.considerFor(ctx, m.firstFound[:n:n], firstWalkClassify)
	m.firstFound = m.firstFound[n:]
	if ctx.Err() != nil || len(m.firstFound) > 0 {
		return
	}
	m.firstPending, m.firstFound, m.firstAt = false, nil, nil
	m.lastCycle = e.now()
	if m.first {
		if err := e.update(func(tx *store.Tx) error { return tx.SetMeta(metaMirrorInit, "1") }); err != nil {
			e.logf("mirror: %v", err)
		}
	}
}

// discoverOld walks the older day directories a few at a time: a session
// started long ago may have been resumed. One cycle over every directory
// starts at most every FullWalk. A tick stats about oldWalkFiles rollouts
// and considers what it listed for at most firstWalkClassify; the rest
// waits for the next tick, which lists nothing new until it is done. So a
// large sessions tree, walked whole with no age cut, never costs one long
// tick.
func (e *Engine) discoverOld(ctx context.Context) {
	m := e.mirror
	if m.firstPending {
		return // the start-up walk covers every directory
	}
	if len(m.oldFound) == 0 {
		now := e.now()
		if len(m.oldDirs) == 0 {
			if now.Sub(m.lastCycle) < e.t.FullWalk {
				return
			}
			m.lastCycle = now
			dirs, err := transcript.DayDirs(e.cfg.SessionsDir)
			if err != nil {
				e.logf("mirror walk: %v", err)
			}
			recent := now.Add(-48 * time.Hour)
			for _, d := range dirs {
				if d.Day.Before(recent.Truncate(24*time.Hour).AddDate(0, 0, -1)) {
					m.oldDirs = append(m.oldDirs, d.Path)
				}
			}
		}
		for len(m.oldDirs) > 0 && len(m.oldFound) < oldWalkFiles {
			dir := m.oldDirs[0]
			m.oldDirs = m.oldDirs[1:]
			f, err := transcript.Walk(dir)
			if err != nil {
				e.logf("mirror walk: %v", err)
			}
			m.oldFound = append(m.oldFound, f...)
		}
	}
	n := e.considerFor(ctx, m.oldFound, firstWalkClassify)
	m.oldFound = m.oldFound[n:]
	if len(m.oldFound) == 0 {
		m.oldFound = nil
	}
}

// discover walks the recent day directories for rollouts not seen yet.
func (e *Engine) discover(ctx context.Context) { e.discoverRecent(ctx, e.now()) }

// discoverRecent walks the recent day directories (the last 48 h, with a
// day of margin either side for time zones). A directory whose mtime did
// not change since its last walk is not listed again (B3): a new rollout
// changes it. Only its pending rollouts are stat'ed then; appends to
// tracked rollouts are mirrorPoll's.
func (e *Engine) discoverRecent(ctx context.Context, now time.Time) {
	m := e.mirror
	if m.recent == nil {
		m.recent = map[string]*recentDir{}
	}
	dirs := recentDayDirs(e.cfg.SessionsDir, now)
	var found []transcript.Found
	walked := map[string][]string{}
	for _, dir := range dirs {
		fi, err := os.Stat(dir)
		if err != nil {
			delete(m.recent, dir)
			continue
		}
		if rd := m.recent[dir]; rd != nil && rd.settled && fi.ModTime().Equal(rd.mtime) {
			for _, p := range rd.pending {
				if info, err := e.statFile(p); err == nil {
					found = append(found, transcript.Found{Path: p, Info: info})
				}
			}
			continue
		}
		f, err := transcript.Walk(dir)
		if err != nil {
			e.logf("mirror walk: %v", err)
			delete(m.recent, dir)
		} else {
			m.recent[dir] = &recentDir{mtime: fi.ModTime(), settled: now.Sub(fi.ModTime()) >= dirSettle}
		}
		paths := make([]string, len(f))
		for i, x := range f {
			paths[i] = x.Path
		}
		walked[dir] = paths
		found = append(found, f...)
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].Info.MTime.Before(found[j].Info.MTime) })
	e.consider(ctx, found)
	// What stays pending after this pass.
	keep := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		keep[dir] = true
		rd := m.recent[dir]
		if rd == nil {
			continue
		}
		paths, ok := walked[dir]
		if !ok {
			paths = rd.pending
		}
		rd.pending = e.mirrorPending(paths)
	}
	for dir := range m.recent {
		if !keep[dir] {
			delete(m.recent, dir)
		}
	}
}

// mirrorPending keeps the rollouts discovery must stat again (see
// recentDir.pending).
func (e *Engine) mirrorPending(paths []string) []string {
	var out []string
	e.mirror.mu.Lock()
	defer e.mirror.mu.Unlock()
	for _, p := range paths {
		if _, tracked := e.mirror.files[p]; tracked {
			continue
		}
		if state, known := e.mirror.known[p]; known && state != store.SrcBaseline {
			continue
		}
		out = append(out, p)
	}
	return out
}

// recentDayDirs are the sessions/YYYY/MM/DD directories the recent walk
// visits: from the day before now-48h to two days after now (UTC dates; a
// local date is within a day of them).
func recentDayDirs(sessionsDir string, now time.Time) []string {
	from := now.UTC().Add(-48*time.Hour).Truncate(24*time.Hour).AddDate(0, 0, -1)
	to := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 2)
	var out []string
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		out = append(out, filepath.Join(sessionsDir, d.Format("2006"), d.Format("01"), d.Format("02")))
	}
	return out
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
		if b, ok := e.newRollout(ctx, f, atStart); ok {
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

// newRollout decides what to do with a rollout seen for the first time. It
// returns a source row to record in bulk (baseline/ignored), or tracks the
// file itself.
func (e *Engine) newRollout(ctx context.Context, f transcript.Found, atStart bool) (store.TranscriptSource, bool) {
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
	e.mirror.mu.Unlock()
	src := store.TranscriptSource{Path: f.Path, ThreadID: meta.ID, Size: f.Info.Size, MTime: ms(f.Info.MTime), Inode: f.Info.Inode}
	e.mu.Lock()
	conv, bound := e.byThread[meta.ID]
	var closed, forked bool
	if cs := e.convs[conv]; bound && cs != nil {
		closed = (cs.state == store.ConvClosed && !cs.transcriptOpen) || cs.kind == store.KindControl // batch B: control Q&A
		forked = cs.forkParent != 0
	}
	delegated := e.delegThreads[meta.ID]
	e.mu.Unlock()
	if delegated {
		// A delegated task's thread: its result goes to the requester,
		// it is not a local session (no chat of its own).
		src.State = store.SrcIgnored
		return src, true
	}
	if !bound && meta.Subagent() {
		src.State = store.SrcIgnored
		return src, true
	}
	if !bound && e.imp.forking.Load() > 0 {
		// Perhaps the child of a fork not bound yet: look again on the
		// next pass (fork.go).
		return store.TranscriptSource{}, false
	}
	switch {
	case bound && closed:
		src.State = store.SrcIgnored
		return src, true
	case bound:
		src.State, src.ConvID = store.SrcTracking, conv
		if forked && !isForkChild(e.st.Meta, conv) {
			// A fork made before this core (converted): its rollout may
			// start with a copy of the parent's history, which is already
			// in the parent chat. A fork of this core recorded where its
			// rollout starts (fork.go), or it starts with its own records.
			src.Offset = f.Info.Size
		}
		e.track(src, catchUpFrom(f.Info, atStart || meta.Time.Before(e.mirror.startedAt)))
		return store.TranscriptSource{}, false
	case e.mirror.first && f.Info.MTime.Before(e.mirror.startedAt):
		src.State, src.Offset = store.SrcBaseline, f.Info.Size
		return src, true
	case !meta.Interactive():
		src.State = store.SrcIgnored
		return src, true
	}
	e.mirrorSession(ctx, src, meta, 0, catchUpFrom(f.Info, atStart || meta.Time.Before(e.mirror.startedAt)))
	return store.TranscriptSource{}, false
}

// promoteBaseline starts mirroring a baselined rollout that grew: a person
// continued an old session.
func (e *Engine) promoteBaseline(ctx context.Context, f transcript.Found, atStart bool) {
	e.mirror.mu.Lock()
	last, seen := e.mirror.checked[f.Path]
	e.mirror.mu.Unlock()
	if seen && last == f.Info {
		return
	}
	stay := func() {
		e.mirror.mu.Lock()
		e.mirror.checked[f.Path] = f.Info
		e.mirror.mu.Unlock()
	}
	var src store.TranscriptSource
	var ok bool
	if err := e.update(func(tx *store.Tx) error {
		var err error
		src, ok, err = tx.Source(f.Path)
		return err
	}); err != nil || !ok {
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
	first := transcript.FirstPrompt(src.Path, firstPromptMax)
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
