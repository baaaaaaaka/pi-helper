package engine

import (
	"container/heap"
	"sort"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const indexedReadChats = 100_000

// Only cold unflagged work chats can stay in deadline order across ticks.
// The small changing set still uses the same priority and fairness rules.
type readSchedule struct {
	background backgroundReads
	active     map[int64]*convState
}

type backgroundReads []*convState

func (q backgroundReads) Len() int           { return len(q) }
func (q backgroundReads) Less(i, j int) bool { return readDeadlineBefore(q[i], q[j]) }
func (q backgroundReads) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].readIndex, q[j].readIndex = i+1, j+1
}
func (q *backgroundReads) Push(value any) {
	cs := value.(*convState)
	*q = append(*q, cs)
	cs.readIndex = len(*q)
}
func (q *backgroundReads) Pop() any {
	i := len(*q) - 1
	cs := (*q)[i]
	(*q)[i] = nil
	*q = (*q)[:i]
	cs.readIndex = 0
	return cs
}

func readDeadlineBefore(a, b *convState) bool {
	if ad, bd := a.readDue(), b.readDue(); !ad.Equal(bd) {
		return ad.Before(bd)
	}
	return a.id < b.id
}

func (e *Engine) readBeforeLocked(a, b *convState) bool {
	if fa, fb := a.id == e.controlID && !a.readOnce, b.id == e.controlID && !b.readOnce; fa != fb {
		return fa // The control chat's first read gates all sending.
	}
	if a.scanDue != b.scanDue {
		return a.scanDue
	}
	if a.scanDue && !a.scanSince.Equal(b.scanSince) {
		return a.scanSince.Before(b.scanSince)
	}
	return readDeadlineBefore(a, b)
}

func (e *Engine) initReadSchedule() {
	if e.scanner == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.readSchedule = &readSchedule{active: make(map[int64]*convState)}
	for _, cs := range e.convs {
		e.indexReadLocked(cs)
	}
}

func (e *Engine) indexReadLocked(cs *convState) {
	q := e.readSchedule
	if q == nil {
		return
	}
	readable := e.readableLocked(cs)
	if readable && e.coldReadLocked(cs, e.now()) && (cs.readIndex > 0 || q.background.Len() < indexedReadChats) {
		delete(q.active, cs.id)
		if cs.readIndex == 0 {
			heap.Push(&q.background, cs)
		} else {
			heap.Fix(&q.background, cs.readIndex-1)
		}
		return
	}
	if cs.readIndex > 0 {
		heap.Remove(&q.background, cs.readIndex-1)
	}
	if readable {
		q.active[cs.id] = cs
	} else {
		delete(q.active, cs.id)
	}
}

func (e *Engine) coldReadLocked(cs *convState, now time.Time) bool {
	return cs.kind == store.KindWork && !cs.scanDue && !e.polledLocked(cs, now)
}

func (e *Engine) readyActiveReadsLocked(now time.Time) (live, flagged []*convState) {
	q := e.readSchedule
	for _, cs := range q.active {
		if e.coldReadLocked(cs, now) && q.background.Len() < indexedReadChats {
			delete(q.active, cs.id)
			heap.Push(&q.background, cs)
		} else if !now.Before(cs.readDue()) {
			if e.liveReadLocked(cs, now) {
				live = append(live, cs)
			} else {
				flagged = append(flagged, cs)
			}
		}
	}
	order := func(candidates []*convState) {
		sort.Slice(candidates, func(i, j int) bool { return e.readBeforeLocked(candidates[i], candidates[j]) })
	}
	order(live)
	order(flagged)
	return live, flagged
}

func (e *Engine) chatReadSpacing() time.Duration {
	if e.readSchedule == nil {
		return e.t.Tick
	}
	// Keep the account token rate available while separating page decodes.
	return min(e.t.Tick, time.Duration(float64(time.Second)/e.cfg.ReadRate))
}

func (e *Engine) chatReadDelay(now time.Time) time.Duration {
	if now.Before(e.nextChatRead) {
		return e.nextChatRead.Sub(now)
	}
	if e.readSchedule == nil || e.liveRun < liveReadsInARow || e.readWaiters.Load() == 0 {
		return 0
	}
	// With one poll per slice, hot chats can take every token before
	// an edit's reader wakes. Leave one slice for waiting readers.
	e.liveRun = 0
	e.nextChatRead = now.Add(e.t.Tick)
	return e.t.Tick
}

func (e *Engine) readDispatchBatch(now time.Time) ([]int64, []bool) {
	if e.readSchedule == nil {
		return e.orderReads(now)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.scheduledReadsLocked(now, 1)
}

func (e *Engine) scheduledReadsLocked(now time.Time, limit int) ([]int64, []bool) {
	q := e.readSchedule
	live, flagged := e.readyActiveReadsLocked(now)
	var ids []int64
	var classes []bool
	run := e.liveRun
	for range limit {
		cold := q.background.Len() > 0 && !now.Before(q.background[0].readDue())
		background := cold || len(flagged) > 0
		useLive := len(live) > 0 && (!background || run < liveReadsInARow)
		var cs *convState
		switch {
		case useLive:
			cs, live, run = live[0], live[1:], run+1
		case len(flagged) > 0 && (!cold || e.readBeforeLocked(flagged[0], q.background[0])):
			cs, flagged, run = flagged[0], flagged[1:], 0
		case cold:
			cs, run = heap.Pop(&q.background).(*convState), 0
		default:
			return ids, classes
		}
		cs.reading = true
		delete(q.active, cs.id)
		ids, classes = append(ids, cs.id), append(classes, useLive)
	}
	return ids, classes
}
