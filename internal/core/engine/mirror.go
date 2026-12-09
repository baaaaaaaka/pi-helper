package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// The mirror posts the turns a person runs in Pi itself (TUI, IDE) to
// the session's work chat: the prompt ("🧑‍💻 User: …") and the final answer of
// every turn the helper did not run.

const (
	mirrorChunk       = 1 << 20   // bytes read per Read call
	mirrorPassMax     = 256 << 10 // transcript bytes read per tick
	mirrorPassRecords = 32
	firstPromptMax    = 256 << 10
	mirrorRecordsMax  = 256
	mirrorOwnerCache  = 1024
)

type mirrorState struct {
	piDiscovery     *piDiscovery
	bound           []string // bindings waiting for the reader to reconsider a pre-discovered source
	mu              sync.Mutex
	progressClients map[string]int64
	progressTurns   map[string]int64
	skipTurns       map[string]bool // helper-owned Pi turn id -> shared transport
	skipOrder       [mirrorOwnerCache]string
	skipNext        int
	files           map[string]*mirrorFile
	poll            *mirrorSchedule
	watch           *mirrorWatch
	blocked         map[int64]map[string]blockedMirrorThread
	rebindJobs      chan rebindRequest
	rebindActive    chan rebindRequest
	rebindResults   chan rebindResult
	known           map[string]string // path -> state of untracked sources (baseline/ignored/missing)
	// checked: the file state of each baseline rollout the last discovery
	// pass looked at and left as baseline; an unchanged file is skipped
	// without a store transaction (review L11).
	checked map[string]baselineMetadata
	// unreadable: rollouts whose first record could not be read (being
	// written, or not a session); re-read only after they change.
	unreadable map[string]transcript.FileInfo
	// oldDirs: day directories older than the recent ones still to be
	// walked in this cycle, a few per discovery tick (bounded work).
	oldDirs []string
	// oldFound: rollouts the cycle listed but has not considered yet; a
	// tick considers them for at most firstWalkClassify.
	oldFound  []transcript.Found
	lastCycle time.Time
	// recent: what the last walk of each recent day directory saw (B3).
	recent map[string]*recentDir
	first  bool // first start of this store: pre-existing rollouts are baselined
	// firstFound is what is left of the start-up walk (B4): every rollout
	// not seen yet, newest first, with its state at start. It is
	// classified a batch per stat tick; firstPending is set until done.
	firstFound []transcript.Found
	// firstAt is the state at start of each rollout still in firstFound:
	// another walk that meets one first classifies it as of the start.
	firstAt      map[string]transcript.FileInfo
	firstPending bool
	startedAt    time.Time
}

// recentDir is what the last walk of a recent day directory saw (B3).
type recentDir struct {
	mtime time.Time
	// settled: the walk ran dirSettle after mtime, so a rollout created
	// within the same mtime tick as an earlier one was listed too.
	settled bool
	// pending are the rollouts re-stat'ed while the directory is
	// unchanged: baselined ones (a person may continue the session),
	// unreadable ones (being written) and any not classified yet.
	// Tracked rollouts are stat'ed by mirrorPoll; ignored ones never
	// change state.
	pending []string
}

// dirSettle is how long after a directory's mtime its listing is trusted
// to be complete (coarse directory timestamps on some file systems).
const dirSettle = 5 * time.Second

// oldWalkFiles bounds the rollouts one discovery tick stats in old day
// directories (a full cycle over every directory, the whole tree with no
// age cut, spreads over many ticks).
const oldWalkFiles = 256

type mirrorFile struct {
	src           store.TranscriptSource
	tracker       *transcript.Tracker
	ownershipErr  error
	scan          transcript.BatchReader
	piScanEnd     int64
	info          transcript.FileInfo
	proof         store.MirrorCheckpoint
	proofHash     mirrorHash
	openVerified  bool
	blocked       bool
	legacyRealign bool
	rebindPending bool
	rebindTried   bool
	rebindRetry   bool
	rebindAt      transcript.FileInfo
	rebindNext    time.Time
	rebindDelay   time.Duration
	// fails and retryAt back off a rollout whose records failed to render
	// (review M7); the records are re-read, never dropped.
	fails   int
	retryAt time.Time
	// nextStat is when mirrorPoll stats the rollout next (B1).
	nextStat       time.Time
	pollIndex      int
	catchUpPending bool
	// catchUpEnd is the file end when this process began catching the
	// rollout up (catchUpSet once known): see catchingUp.
	catchUpEnd int64
	catchUpSet bool
	// held: the rollout's resume point is being checked against its
	// chat's history (history_check.go); nothing is read until decided.
	// proven: the end of the newest record the check found in the chat;
	// records up to it are not posted.
	held   bool
	proven int64
	// ns and keepTeams are set by a history import (import.go): the
	// delivery key namespace ("" = the thread id) and the file end up to
	// which helper-run turns are mirrored too.
	ns        string
	keepTeams int64
	// An explicit history import displays past answers without sending
	// their files again. Startup catch-up still can send files.
	historyEnd  int64
	historyKind string
	// infoSaved is the tracker settings last persisted.
	infoSaved store.SourceInfo
}

// catchingUp is the one boundary between catch-up and live mirroring
// (coordinator decision, parity round 2026-11-05). A record that already
// existed when its source began catching up is catch-up: the source was
// behind its end when the engine started (a converted store included), or
// it is an old session found by discovery. Catch-up preserves all selected
// content and notifies nobody. A record past that end is live and can
// produce an owner notification for its final.
func (f *mirrorFile) catchingUp(o transcript.Output) bool { return o.End <= f.catchUpEnd }

func (f *mirrorFile) scanPosition() int64 {
	if f.tracker != nil {
		if scanned, pi := f.tracker.PiReadOffset(); pi {
			return max(f.piScanEnd, scanned)
		}
	}
	return f.scan.Position(f.readOffset())
}

func (f *mirrorFile) readOffset() int64 {
	if f.tracker != nil {
		return f.tracker.Offset()
	}
	return f.src.Offset
}

// catchUpFrom sets the catch-up end of a rollout first seen in state at:
// what it held then if it existed when the engine started (atStart), else
// nothing (a session started since is live from its first record).
func catchUpFrom(at transcript.FileInfo, atStart bool) int64 {
	if atStart {
		return at.Size
	}
	return 0
}

func realignKey(srcID int64) string { return fmt.Sprintf("%s%d", metaRealignPrefix, srcID) }

func interruptedMirrorRealign(marker string, off int64) bool {
	if marker == "" {
		return false
	}
	end, ok := strings.CutPrefix(marker, "end:")
	n, err := strconv.ParseInt(end, 10, 64)
	return !ok || err != nil || n <= 0 || off < n
}

// restoreInfo seeds a resumed tracker from typed, last-observed settings.
func (e *Engine) restoreInfo(f *mirrorFile, t *transcript.Tracker) {
	if f.src.ID == 0 || f.src.Offset == 0 {
		return
	}
	var saved store.SourceInfo
	var ok bool
	if err := e.st.Read(func(tx *store.Tx) (err error) { saved, ok, err = tx.SourceInfo(f.src.ID); return }); err != nil || !ok {
		return
	}
	i := transcript.Info{Model: saved.Model, Effort: saved.Effort, Tier: saved.Tier}
	if saved.HasGoal {
		i.Goal = &transcript.Goal{Objective: saved.GoalObjective, Status: saved.GoalStatus}
	}
	t.SetInfo(i)
	f.infoSaved = saved
}

func sourceInfo(i transcript.Info) store.SourceInfo {
	n := store.SourceInfo{Model: i.Model, Effort: i.Effort, Tier: i.Tier, HasGoal: i.Goal != nil}
	if i.Goal != nil {
		n.GoalObjective = i.Goal.Objective
		n.GoalStatus = i.Goal.Status
	}
	return n
}

func (e *Engine) mirrorSkipTurnMode(codexTurnID string, shared bool) {
	m := e.mirror
	if m == nil || codexTurnID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.skipTurns[codexTurnID]; !exists {
		delete(m.skipTurns, m.skipOrder[m.skipNext])
		m.skipOrder[m.skipNext] = codexTurnID
		m.skipNext = (m.skipNext + 1) % len(m.skipOrder)
	}
	m.skipTurns[codexTurnID] = shared
}

// mirrorBound is called when a conversation gets a (new) thread.
func (e *Engine) mirrorBound(threadID string, conv int64) {
	if e.mirror != nil {
		e.mirror.mu.Lock()
		e.mirror.bound = append(e.mirror.bound, threadID)
		e.mirror.mu.Unlock()
		wake(e.mirrorWake)
	}
}

// skip reports helper-run turns: by client id (every helper turn key starts
// with "pih-"), or by the Pi turn ids recorded on turns (legacy turns).
func (e *Engine) mirrorSkip(f *mirrorFile, clientID, turnID string) bool {
	if strings.HasPrefix(clientID, "pih-") {
		return true
	}
	if turnID == "" {
		return false
	}
	e.mirror.mu.Lock()
	shared, owned := e.mirror.skipTurns[turnID]
	e.mirror.mu.Unlock()
	if !owned && f.ownershipErr == nil {
		var err error
		shared, owned, err = e.st.CodexTurnMode(turnID)
		f.ownershipErr = err
	}
	return owned && (clientID == "" || !shared)
}

func (e *Engine) mirrorInit() error {
	m := &mirrorState{unreadable: map[string]transcript.FileInfo{}, startedAt: e.now(), skipTurns: make(map[string]bool, mirrorOwnerCache)}
	m.blocked = make(map[int64]map[string]blockedMirrorThread)
	m.rebindActive = make(chan rebindRequest, 2)
	m.rebindResults = make(chan rebindResult)
	proofs, err := e.st.MirrorCheckpoints()
	if err != nil {
		return err
	}
	meta, err := e.loadMirrorMeta()
	if err != nil {
		return err
	}
	m.progressTurns, m.progressClients = make(map[string]int64), make(map[string]int64)
	v, _, err := e.st.Meta(metaMirrorInit)
	if err != nil {
		return err
	}
	from, _, err := e.st.Meta(store.MetaMigratedFrom)
	if err != nil {
		return err
	}
	// A fresh install baselines every existing rollout (no flood for a new
	// user). A migrated store is not fresh: the converter left the
	// unlinked interactive rollouts, however old, without a source row for
	// discovery to catch up (no window, owner decision 2026-11-05).
	m.first = v == "" && from == ""
	srcs, err := e.st.Sources()
	if err != nil {
		return err
	}
	// A directory move can change every identity in the same tick. Keep
	// one small request per known file, up to the cap, so the worker can
	// drain the checks without waiting for the parked stat interval.
	m.rebindJobs = make(chan rebindRequest, min(max(len(srcs), 16), 1024))
	e.mirror = m
	e.importLoad() // import.go
	e.restoreMirrorFiles(srcs, proofs, meta)
	e.mirrorHistory()
	return nil
}

type mirrorMeta struct{ legacy, namespaces map[string]string }

func (e *Engine) loadMirrorMeta() (mirrorMeta, error) {
	var data mirrorMeta
	err := e.st.Read(func(tx *store.Tx) error {
		var err error
		data.legacy, err = tx.MetaPrefix(metaRealignPrefix)
		if err != nil {
			return err
		}
		data.namespaces, err = tx.MetaPrefix(metaMirrorNSPrefix)
		return err
	})
	return data, err
}

func (e *Engine) restoreMirrorFiles(srcs []store.TranscriptSource, proofs map[int64]store.MirrorCheckpoint, meta mirrorMeta) {
	m := e.mirror
	var baselines, tracking int
	for _, src := range srcs {
		switch src.State {
		case store.SrcBaseline:
			baselines++
		case store.SrcTracking:
			tracking++
		}
	}
	m.known = make(map[string]string, len(srcs)-tracking)
	m.checked = make(map[string]baselineMetadata, baselines)
	m.files = make(map[string]*mirrorFile, tracking)
	for _, s := range srcs {
		if s.State == store.SrcBaseline {
			m.known[s.Path] = store.SrcBaseline
			m.checked[s.Path] = baselineMetadata{size: s.Size, mtime: s.MTime, inode: s.Inode, device: proofs[s.ID].Device}
			continue
		}
		if _, ok := transcript.ParsePiThreadID(s.ThreadID); !ok && e.fixtureDiscovery == nil {
			continue
		}
		if s.State != store.SrcTracking || s.ConvID == 0 || !e.convOpen(s.ConvID) {
			m.known[s.Path] = s.State
			if s.State == store.SrcTracking {
				m.known[s.Path] = store.SrcIgnored // closed conversation: not tracked
			}
			continue
		}
		proof := proofs[s.ID]
		f := &mirrorFile{src: s, proof: proof,
			info:          transcript.FileInfo{Size: s.Size, MTime: fromMS(s.MTime), Inode: s.Inode, Device: proof.Device},
			legacyRealign: interruptedMirrorRealign(meta.legacy[realignKey(s.ID)], s.Offset)}
		if f.legacyRealign {
			e.mirrorBlocked(f, true)
			e.logf("mirror: %s paused after interrupted legacy recovery (chat %d); review before running helper publish-history full", filepath.Base(s.Path), s.ConvID)
		}
		f.ns = meta.namespaces[mirrorNSKey(s.ID)]
		e.restoreMirrorImport(f)
		m.files[s.Path] = f
	}
}

func (e *Engine) convOpen(id int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	cs := e.convs[id]
	// The control chat's Pi questions are not mirrored (batch B).
	return cs != nil && (cs.state != store.ConvClosed || cs.transcriptOpen) && cs.kind != store.KindControl
}

// mirrorLoop watches the configured session root.
func (e *Engine) mirrorLoop(ctx context.Context) {
	if e.mirror == nil {
		if err := e.mirrorInit(); err != nil {
			e.logf("mirror: %v", err)
			e.catchUpReading.Store(false)
			return
		}
	}
	// A slow verification never holds the mirror or the Teams sender.
	var verify sync.WaitGroup
	verifyCtx, cancelVerify := context.WithCancel(ctx)
	verify.Go(func() { e.mirrorVerifyLoop(verifyCtx, e.mirror.rebindJobs) })
	verify.Go(func() { e.mirrorVerifyLoop(verifyCtx, e.mirror.rebindActive) })
	defer func() { cancelVerify(); verify.Wait() }()
	m := e.mirror
	m.watch = openMirrorWatch()
	defer m.watch.close()
	if e.fixtureDiscovery != nil {
		e.fixtureDiscovery.start()
	} else {
		e.discoverPi(ctx)
		defer e.closePiDiscovery()
	}
	e.initMirrorSchedule()
	e.runMirrorPoll(ctx)
}

func (e *Engine) runMirrorPoll(ctx context.Context) {
	now := e.now()
	statAt, discoverAt := now.Add(e.t.MirrorStat), now.Add(e.t.Discovery)
	var sliceAt, nextWakeDiscovery time.Time
	timer := time.NewTimer(min(e.t.MirrorStat, e.t.Discovery))
	defer timer.Stop()
	for {
		var rebind *rebindResult
		var event mirrorEvent
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-e.mirrorWake:
			event = mirrorChanged
		case result := <-e.mirror.rebindResults:
			rebind = &result
		case <-e.historyWake:
			event = mirrorHistoryChanged
		}
		started := e.tickStart("mirror")
		now := e.now()
		if rebind != nil {
			e.applyMirrorRebind(*rebind)
		}
		discovery := !now.Before(discoverAt)
		if discovery {
			discoverAt = nextPeriodicAt(discoverAt, now, e.t.Discovery)
		}
		if !now.Before(statAt) {
			statAt = nextPeriodicAt(statAt, now, e.t.MirrorStat)
			e.pollMirrorStartup(ctx, discovery)
		}
		e.handleMirrorEvent(ctx, event, discovery, now, &nextWakeDiscovery)
		e.reconsiderBoundSources(ctx)
		if !now.Before(sliceAt) {
			sliceAt = time.Time{}
			if e.mirrorPoll(ctx) {
				sliceAt = e.now().Add(min(mirrorSliceDelay, e.t.Tick))
			}
		}
		e.catchUpReading.Store(e.catchUpPending())
		e.tickEnd("mirror", &started)
		timer.Reset(mirrorPollDelay(e.now(), statAt, discoverAt, sliceAt))
	}
}

type mirrorEvent uint8

const (
	mirrorChanged mirrorEvent = iota + 1
	mirrorHistoryChanged
)

func nextPeriodicAt(at, now time.Time, period time.Duration) time.Time {
	return at.Add((now.Sub(at)/period + 1) * period)
}

func mirrorPollDelay(now, statAt, discoverAt, sliceAt time.Time) time.Duration {
	wait := min(statAt.Sub(now), discoverAt.Sub(now))
	if !sliceAt.IsZero() {
		wait = min(wait, sliceAt.Sub(now))
	}
	return wait
}

func (e *Engine) pollMirrorStartup(ctx context.Context, discovery bool) {
	if e.fixtureDiscovery != nil {
		e.fixtureDiscovery.first(ctx)
	} else if !discovery {
		d := e.mirror.piDiscovery
		if e.mirror.firstPending || (d != nil && (len(d.deferred) > 0 || len(d.changed) > 0)) {
			e.discoverPi(ctx)
		}
	}
}

func (e *Engine) handleMirrorEvent(ctx context.Context, event mirrorEvent, discovery bool, now time.Time, nextWake *time.Time) {
	if event == mirrorHistoryChanged {
		e.mirrorHistory()
	}
	if discovery {
		e.discover(ctx)
		if e.fixtureDiscovery != nil {
			e.fixtureDiscovery.old(ctx)
		}
	} else if event == mirrorChanged && !now.Before(*nextWake) {
		e.discover(ctx)
		*nextWake = now.Add(e.t.MirrorStat)
	}
}

// catchUpPending reports whether the catch-up still has records to read:
// the start-up walk is not done, or a rollout was not read up to its
// catch-up end yet. Its chat may not exist yet, so the new-chat summary
// waits for it (announcePass).
func (e *Engine) catchUpPending() bool {
	m := e.mirror
	if m.firstPending {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.poll.pending > 0
}

// sameFile reports whether two stats of a rollout show the same file. The
// store keeps the mtime in milliseconds (W1c): a file restored at start-up
// compares equal to its nanosecond stat, so an unchanged rollout is not
// read again, with its own transaction, on every helper start.
func sameFile(a, b transcript.FileInfo) bool {
	return a.Size == b.Size && sameMirrorIdentity(a, b) && ms(a.MTime) == ms(b.MTime)
}

// mirrorStatEvery is the stat period of a tracked rollout last modified at
// mtime (B1): MirrorStat while it changed within MirrorHotFor or its
// conversation runs a turn, MirrorParkedStat when its conversation is
// parked (a local session wakes it within that bound), MirrorIdleStat
// otherwise.
func (e *Engine) mirrorStatEvery(conv int64, mtime, now time.Time) time.Duration {
	if now.Sub(mtime) < e.t.MirrorHotFor {
		return e.t.MirrorStat
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	cs := e.convs[conv]
	switch {
	case cs == nil:
		return e.t.MirrorIdleStat
	case cs.running != nil || cs.transcriptOpen:
		return e.t.MirrorStat
	case cs.state == store.ConvParked:
		return e.t.MirrorParkedStat
	}
	return e.t.MirrorIdleStat
}

// pathHash is a stable hash of a path (FNV-1a).
func pathHash(p string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(p); i++ {
		h ^= uint64(p[i])
		h *= 1099511628211
	}
	return h
}

func (e *Engine) removeMirrorFile(f *mirrorFile) {
	e.mirror.mu.Lock()
	defer e.mirror.mu.Unlock()
	e.setMirrorBlocked(f, false)
	e.mirror.ignoreFileLocked(f.src.Path)
}
