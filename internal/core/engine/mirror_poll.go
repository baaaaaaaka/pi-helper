package engine

import (
	"container/heap"
	"context"
	"slices"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	mirrorTickStats  = 64
	mirrorSliceDelay = 20 * time.Millisecond
	mirrorTickWork   = 4 * time.Millisecond
	mirrorWatchSweep = 5 * time.Minute
)

// Each registered source has one deadline. Only files with new work or
// an expired safety check enter the poll, even when another loop wakes it.
type mirrorSchedule struct {
	due     mirrorDeadlines
	byConv  map[int64][]*mirrorFile
	pending int
}

type mirrorDeadlines []*mirrorFile

func (q mirrorDeadlines) Len() int           { return len(q) }
func (q mirrorDeadlines) Less(i, j int) bool { return q[i].nextStat.Before(q[j].nextStat) }
func (q mirrorDeadlines) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].pollIndex, q[j].pollIndex = i+1, j+1
}
func (q *mirrorDeadlines) Push(value any) {
	f := value.(*mirrorFile)
	*q = append(*q, f)
	f.pollIndex = len(*q)
}
func (q *mirrorDeadlines) Pop() any {
	last := len(*q) - 1
	f := (*q)[last]
	(*q)[last] = nil
	*q = (*q)[:last]
	f.pollIndex = 0
	return f
}

func (e *Engine) initMirrorSchedule() {
	m := e.mirror
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.poll != nil {
		return
	}
	m.poll = &mirrorSchedule{byConv: make(map[int64][]*mirrorFile)}
	for _, f := range m.files {
		m.registerFileLocked(f)
	}
}

func (m *mirrorState) registerFileLocked(f *mirrorFile) {
	conv := f.src.ConvID
	m.poll.byConv[conv] = append(m.poll.byConv[conv], f)
	m.scheduleSoonLocked(f, f.nextStat)
}

func (m *mirrorState) addFileLocked(f *mirrorFile) {
	path := f.src.Path
	m.removeFileLocked(path)
	m.files[path] = f
	delete(m.known, path)
	delete(m.checked, path)
	if m.poll != nil {
		m.registerFileLocked(f)
	}
}

func (m *mirrorState) ignoreFileLocked(path string) {
	m.removeFileLocked(path)
	m.known[path] = store.SrcIgnored
}

func (m *mirrorState) removeFileLocked(path string) {
	f := m.files[path]
	if f != nil && m.poll != nil {
		group := m.poll.byConv[f.src.ConvID]
		i := slices.Index(group, f)
		group = slices.Delete(group, i, i+1)
		m.poll.byConv[f.src.ConvID] = group
		if len(group) == 0 {
			delete(m.poll.byConv, f.src.ConvID)
		}
		if f.pollIndex > 0 {
			heap.Remove(&m.poll.due, f.pollIndex-1)
		}
		if f.catchUpPending {
			m.poll.pending--
		}
	}
	delete(m.files, path)
}

func (m *mirrorState) scheduleSoonLocked(f *mirrorFile, at time.Time) {
	if m.poll == nil {
		f.nextStat = at
		return
	}
	if m.files[f.src.Path] != f {
		return
	}
	pending := !f.blocked && (!f.catchUpSet || f.readOffset() < f.catchUpEnd)
	if pending != f.catchUpPending {
		if pending {
			m.poll.pending++
		} else {
			m.poll.pending--
		}
		f.catchUpPending = pending
	}
	m.moveMirrorDeadlineLocked(f, at)
}

func (e *Engine) wakeMirrorConv(conv int64) {
	m := e.mirror
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.poll != nil {
		for _, f := range m.poll.byConv[conv] {
			// The tracker belongs to the mirror goroutine.
			m.moveMirrorDeadlineLocked(f, e.now())
		}
	}
	m.mu.Unlock()
	wake(e.mirrorWake)
}

func (m *mirrorState) moveMirrorDeadlineLocked(f *mirrorFile, at time.Time) {
	if f.pollIndex == 0 {
		f.nextStat = at
		heap.Push(&m.poll.due, f)
	} else if at.Before(f.nextStat) {
		f.nextStat = at
		heap.Fix(&m.poll.due, f.pollIndex-1)
	}
}

type mirrorPollReason int

const (
	mirrorDeadline mirrorPollReason = iota
	mirrorInitialStat
)

func (m *mirrorState) takeDue(now time.Time) (*mirrorFile, mirrorPollReason) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.poll.due) == 0 || m.poll.due[0].nextStat.After(now) {
		return nil, mirrorDeadline
	}
	f := heap.Pop(&m.poll.due).(*mirrorFile)
	if f.nextStat.IsZero() {
		return f, mirrorInitialStat
	}
	return f, mirrorDeadline
}

func (e *Engine) mirrorPoll(ctx context.Context) bool {
	e.initMirrorSchedule()
	e.importApply(ctx)
	m := e.mirror
	now := e.now()
	events := m.watch.poll(m, now)
	for range mirrorTickStats {
		if ctx.Err() != nil {
			return false
		}
		f, reason := m.takeDue(now)
		if f == nil {
			return events
		}
		at, read := e.pollMirrorFile(ctx, f, now, reason)
		m.mu.Lock()
		m.scheduleSoonLocked(f, at)
		m.mu.Unlock()
		if read || e.now().Sub(now) >= mirrorTickWork {
			break
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return events || (len(m.poll.due) > 0 && !m.poll.due[0].nextStat.After(e.now()))
}

func (e *Engine) pollMirrorFile(ctx context.Context, f *mirrorFile, now time.Time, reason mirrorPollReason) (time.Time, bool) {
	if !e.convOpen(f.src.ConvID) {
		e.removeMirrorFile(f)
		return now, false
	}
	info, watched, err := e.statMirrorPath(f.src.Path)
	if err != nil {
		e.mirrorBlocked(f, true)
		return now.Add(e.mirrorStatEvery(f.src.ConvID, f.info.MTime, now)), false
	}
	every := e.mirrorStatEvery(f.src.ConvID, info.MTime, now)
	if !f.catchUpSet {
		f.catchUpSet = true
		if f.readOffset() < info.Size {
			f.catchUpEnd = info.Size
		}
	}
	if f.legacyRealign {
		return now.Add(every), false
	}
	if mirrorIdentityChanged(f.proof, f.src, info, f.readOffset()) ||
		(f.blocked && f.rebindTried && sameMirrorIdentity(info, f.rebindAt)) {
		e.queueMirrorRebind(f, info)
		return now.Add(every), false
	}
	if f.held {
		return now.Add(every), false
	}
	safe := e.mirrorSafetyCheck(f, now, every, mirrorPollStatus{reason: reason, watched: watched})
	if len(f.proof.Window) != 0 && sameFile(info, f.info) && f.scan.Position(f.readOffset()) >= info.Size {
		e.mirrorBlocked(f, false)
		if f.readOffset() >= info.Size {
			e.settleProgressAtEOF(f, info, now)
		}
		return safe, false
	}
	return e.readDueMirror(ctx, f, info, now, safe, now.Add(every))
}

func (e *Engine) readDueMirror(ctx context.Context, f *mirrorFile, info transcript.FileInfo, now, safe, retry time.Time) (time.Time, bool) {
	if now.Before(f.retryAt) {
		return f.retryAt, false
	}
	blocked, err := e.st.PendingAtLeast(f.src.ConvID, mirrorRecordsMax)
	if err != nil {
		e.logf("mirror backlog: %v", err)
	}
	if blocked || err != nil {
		return retry, false
	}
	before := f.scan.Position(f.readOffset())
	e.mirrorRead(ctx, f, info)
	after := f.scan.Position(f.readOffset())
	switch {
	case now.Before(f.retryAt):
		return f.retryAt, true
	case f.blocked:
		return retry, true
	case after < info.Size && after > before:
		return now, true
	case after < info.Size || len(f.proof.Window) == 0 || !sameFile(info, f.info):
		return retry, true
	default:
		return safe, true
	}
}

type mirrorPollStatus struct {
	reason  mirrorPollReason
	watched bool
}

func (e *Engine) mirrorSafetyCheck(f *mirrorFile, now time.Time, every time.Duration, status mirrorPollStatus) time.Time {
	e.mu.Lock()
	cs := e.convs[f.src.ConvID]
	active := cs != nil && (cs.running != nil || cs.transcriptOpen || cs.state == store.ConvCreating)
	e.mu.Unlock()
	if !active && !f.blocked && status.watched {
		sweep := max(every, min(e.t.FullWalk, mirrorWatchSweep))
		if status.reason == mirrorInitialStat && sweep > every {
			return now.Add(every + time.Duration(pathHash(f.src.Path)%uint64(sweep-every)))
		}
		return now.Add(sweep)
	}
	if status.reason == mirrorInitialStat && every > 0 {
		every = time.Duration(pathHash(f.src.Path) % uint64(every))
	}
	return now.Add(every)
}

func (e *Engine) statMirrorPath(path string) (transcript.FileInfo, bool, error) {
	if info, watched := e.mirror.watch.stat(path); watched {
		return info, true, nil
	}
	info, err := e.statFile(path)
	return info, false, err
}
