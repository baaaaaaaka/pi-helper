package delegation

import (
	"sort"
	"strings"
	"time"
)

// Frozen in-memory retention oracle; never used by the new runtime.
func (s *Store) Prune(now time.Time, retention time.Duration) {
	if s == nil {
		return
	}
	if now.IsZero() {
		now = time.Unix(1800000000, 0).UTC()
	}
	if retention <= 0 {
		retention = DefaultStoreRetention
	}
	cutoff := now.Add(-retention)
	prunedDelegations := map[string]bool{}
	if len(s.Records) > 0 {
		byID := map[string][]Record{}
		for _, record := range s.Records {
			if id := strings.TrimSpace(record.DelegationID); id != "" {
				byID[id] = append(byID[id], record)
			}
		}
		for id, records := range byID {
			state := Reduce(records, now)
			if !terminalOrExpiredState(state) {
				continue
			}
			if t := stateTime(state); !t.IsZero() && t.Before(cutoff) {
				prunedDelegations[id] = true
			}
		}
		if len(prunedDelegations) > 0 {
			next := s.Records[:0]
			for _, record := range s.Records {
				if !prunedDelegations[record.DelegationID] {
					next = append(next, record)
				}
			}
			s.Records = next
		}
	}
	for id, outbox := range s.Outbox {
		if prunedDelegations[outbox.DelegationID] || pruneOutboxRecord(outbox, cutoff) {
			delete(s.Outbox, id)
		}
	}
	for id := range s.Routes {
		if prunedDelegations[id] {
			delete(s.Routes, id)
		}
	}
	for id, thread := range s.RemoteThreads {
		expiresAt := parseRecordTime(thread.ExpiresAt)
		updatedAt := parseRecordTime(firstNonEmptyString(thread.LastUsedAt, thread.UpdatedAt, thread.CreatedAt))
		if thread.State != RemoteThreadStateActive && ((!expiresAt.IsZero() && expiresAt.Before(cutoff)) || (!updatedAt.IsZero() && updatedAt.Before(cutoff))) {
			delete(s.RemoteThreads, id)
		}
	}
	for id, execution := range s.Executions {
		if prunedDelegations[id] || (terminalExecutionStatus(execution.Status) && parseRecordTime(execution.UpdatedAt).Before(cutoff)) {
			delete(s.Executions, id)
		}
	}
	for chatID, cursor := range s.InboxCursors {
		updatedAt := parseRecordTime(cursor.UpdatedAt)
		if !updatedAt.IsZero() && updatedAt.Before(cutoff) {
			delete(s.InboxCursors, chatID)
		}
	}
	for chatID, backoff := range s.InboxBackoffs {
		blockedUntil := parseRecordTime(backoff.BlockedUntil)
		updatedAt := parseRecordTime(backoff.UpdatedAt)
		if (!blockedUntil.IsZero() && blockedUntil.Before(cutoff)) || (!updatedAt.IsZero() && updatedAt.Before(cutoff)) {
			delete(s.InboxBackoffs, chatID)
		}
	}
}

func newStore() Store {
	return Store{
		SchemaVersion: 1,
		Routes:        map[string]Route{},
		RemoteThreads: map[string]RemoteThread{},
		Executions:    map[string]ExecutionFence{},
		Outbox:        map[string]OutboxRecord{},
		InboxCursors:  map[string]InboxCursor{},
		InboxBackoffs: map[string]InboxBackoff{},
	}
}

type Store struct {
	SchemaVersion int                       `json:"schema_version"`
	Records       []Record                  `json:"records"`
	Routes        map[string]Route          `json:"routes,omitempty"`
	RemoteThreads map[string]RemoteThread   `json:"remote_threads,omitempty"`
	Executions    map[string]ExecutionFence `json:"executions,omitempty"`
	Outbox        map[string]OutboxRecord   `json:"outbox,omitempty"`
	InboxCursors  map[string]InboxCursor    `json:"inbox_cursors,omitempty"`
	InboxBackoffs map[string]InboxBackoff   `json:"inbox_backoffs,omitempty"`
}

func (s *Store) EnsureRoutes() {
	if s.Routes == nil {
		s.Routes = map[string]Route{}
	}
}

func (s *Store) EnsureRemoteThreads() {
	if s.RemoteThreads == nil {
		s.RemoteThreads = map[string]RemoteThread{}
	}
}

func (s *Store) EnsureExecutions() {
	if s.Executions == nil {
		s.Executions = map[string]ExecutionFence{}
	}
}

func (s *Store) EnsureOutbox() {
	if s.Outbox == nil {
		s.Outbox = map[string]OutboxRecord{}
	}
}

func (s *Store) EnsureInboxCursors() {
	if s.InboxCursors == nil {
		s.InboxCursors = map[string]InboxCursor{}
	}
}

func (s *Store) EnsureInboxBackoffs() {
	if s.InboxBackoffs == nil {
		s.InboxBackoffs = map[string]InboxBackoff{}
	}
}

func (s *Store) UpsertRoute(route Route) {
	if s == nil {
		return
	}
	s.EnsureRoutes()
	route.DelegationID = strings.TrimSpace(route.DelegationID)
	if route.DelegationID == "" {
		return
	}
	if strings.TrimSpace(route.CreatedAt) == "" {
		if existing, ok := s.Routes[route.DelegationID]; ok {
			route.CreatedAt = existing.CreatedAt
		}
		if strings.TrimSpace(route.CreatedAt) == "" {
			route.CreatedAt = route.UpdatedAt
		}
	}
	s.Routes[route.DelegationID] = route
}

func (s *Store) UpsertRemoteThread(thread RemoteThread) {
	if s == nil {
		return
	}
	s.EnsureRemoteThreads()
	thread.ThreadID = strings.TrimSpace(thread.ThreadID)
	if thread.ThreadID == "" {
		return
	}
	thread = normalizeRemoteThread(thread, s.RemoteThreads[thread.ThreadID])
	s.RemoteThreads[thread.ThreadID] = thread
}

func (s *Store) UpsertExecution(fence ExecutionFence) {
	if s == nil {
		return
	}
	s.EnsureExecutions()
	fence.DelegationID = strings.TrimSpace(fence.DelegationID)
	if fence.DelegationID == "" {
		return
	}
	if strings.TrimSpace(fence.StartedAt) == "" {
		if existing, ok := s.Executions[fence.DelegationID]; ok {
			fence.StartedAt = existing.StartedAt
		}
	}
	s.Executions[fence.DelegationID] = fence
}

func (s *Store) UpsertOutbox(record OutboxRecord) {
	if s == nil {
		return
	}
	s.EnsureOutbox()
	record.RecordID = strings.TrimSpace(record.RecordID)
	if record.RecordID == "" {
		return
	}
	if strings.TrimSpace(record.Status) == "" {
		record.Status = OutboxPending
	}
	if strings.TrimSpace(record.CreatedAt) == "" {
		if existing, ok := s.Outbox[record.RecordID]; ok {
			record.CreatedAt = existing.CreatedAt
		}
	}
	s.Outbox[record.RecordID] = record
}

func (s *Store) UpsertInboxCursor(cursor InboxCursor) {
	if s == nil {
		return
	}
	s.EnsureInboxCursors()
	cursor.ChatID = strings.TrimSpace(cursor.ChatID)
	if cursor.ChatID == "" {
		return
	}
	s.InboxCursors[cursor.ChatID] = cursor
}

func (s *Store) UpsertInboxBackoff(backoff InboxBackoff) {
	if s == nil {
		return
	}
	s.EnsureInboxBackoffs()
	backoff.ChatID = strings.TrimSpace(backoff.ChatID)
	if backoff.ChatID == "" {
		return
	}
	s.InboxBackoffs[backoff.ChatID] = backoff
}

func (s Store) ExecutionForID(delegationID string) (ExecutionFence, bool) {
	delegationID = strings.TrimSpace(delegationID)
	if delegationID == "" || s.Executions == nil {
		return ExecutionFence{}, false
	}
	fence, ok := s.Executions[delegationID]
	return fence, ok
}

func (s Store) OutboxForRecordID(recordID string) (OutboxRecord, bool) {
	recordID = strings.TrimSpace(recordID)
	if recordID == "" || s.Outbox == nil {
		return OutboxRecord{}, false
	}
	record, ok := s.Outbox[recordID]
	return record, ok
}

func (s Store) InboxCursorForChat(chatID string) (InboxCursor, bool) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" || s.InboxCursors == nil {
		return InboxCursor{}, false
	}
	cursor, ok := s.InboxCursors[chatID]
	return cursor, ok
}

func (s Store) InboxBackoffForChat(chatID string) (InboxBackoff, bool) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" || s.InboxBackoffs == nil {
		return InboxBackoff{}, false
	}
	backoff, ok := s.InboxBackoffs[chatID]
	return backoff, ok
}

func (s Store) RouteForID(delegationID string) (Route, bool) {
	delegationID = strings.TrimSpace(delegationID)
	if delegationID == "" || s.Routes == nil {
		return Route{}, false
	}
	route, ok := s.Routes[delegationID]
	return route, ok
}

func (s Store) RemoteThreadForID(threadID string) (RemoteThread, bool) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" || s.RemoteThreads == nil {
		return RemoteThread{}, false
	}
	thread, ok := s.RemoteThreads[threadID]
	return thread, ok
}

func (s Store) RemoteThreadsForMachine(machineID string) []RemoteThread {
	machineID = strings.TrimSpace(machineID)
	if machineID == "" || s.RemoteThreads == nil {
		return nil
	}
	out := make([]RemoteThread, 0)
	for _, thread := range s.RemoteThreads {
		if strings.TrimSpace(thread.MachineID) == machineID {
			out = append(out, thread)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return parseRecordTime(firstNonEmptyString(out[i].LastUsedAt, out[i].UpdatedAt, out[i].CreatedAt)).After(parseRecordTime(firstNonEmptyString(out[j].LastUsedAt, out[j].UpdatedAt, out[j].CreatedAt)))
	})
	return out
}
