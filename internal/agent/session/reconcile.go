package session

const maxRecentIDs = 4096

// entryIDs keeps a rolling set of anchors without retaining session payloads.
type entryIDs struct {
	set   map[string]struct{}
	order []string
	next  int
}

func (ids entryIDs) has(id string) bool {
	_, ok := ids.set[id]
	return ok
}

func (ids *entryIDs) add(id string) {
	if id == "" || ids.has(id) {
		return
	}
	if ids.set == nil {
		ids.set = make(map[string]struct{})
	}
	if len(ids.order) < maxRecentIDs {
		ids.order = append(ids.order, id)
	} else {
		delete(ids.set, ids.order[ids.next])
		ids.order[ids.next] = id
		ids.next = (ids.next + 1) % maxRecentIDs
	}
	ids.set[id] = struct{}{}
}

func (r *Reader) startReplay(end int64) {
	// Keep the old segment anchors intact while a large replacement is
	// read in batches. Otherwise older entries could evict the anchors
	// before the rescan reaches them.
	if r.replay.set == nil {
		r.replay, r.recent = r.recent, entryIDs{}
	}
	r.replayEnd = end
}

func (r *Reader) publish(entries []Entry) []Entry {
	next := r.progress.cursor
	if next.Identity.HeaderID == "" {
		return nil
	}
	if r.checkpoint.Identity.HeaderID != next.Identity.HeaderID {
		r.replay, r.recent, r.replayEnd = entryIDs{}, entryIDs{}, 0
	}
	out := entries[:0]
	for _, entry := range entries {
		if !r.replay.has(entry.ID) && !r.recent.has(entry.ID) {
			out = append(out, entry)
		}
		r.recent.add(entry.ID)
	}
	clear(entries[len(out):])
	if r.replayEnd > 0 && r.progress.scan.end >= r.replayEnd {
		r.replay, r.replayEnd = entryIDs{}, 0
	}
	r.checkpoint = next
	return out
}
