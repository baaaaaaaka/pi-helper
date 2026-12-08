package delegation

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
)

func SourceKey(sourceSessionID string, sourceTurnID string, parentID string, targetMachineID string, spec TaskSpec) (string, error) {
	specHash, err := spec.Hash()
	if err != nil {
		return "", err
	}
	parts := []string{
		strings.TrimSpace(sourceSessionID),
		strings.TrimSpace(sourceTurnID),
		strings.TrimSpace(parentID),
		strings.TrimSpace(targetMachineID),
		specHash,
	}
	return "src_" + shortHashString(strings.Join(parts, "\x00"), 32), nil
}

func DelegationID(sourceKey string) string {
	return "del_" + shortHashString(strings.TrimSpace(sourceKey), 32)
}

func NewRequestRecord(sourceSessionID string, sourceTurnID string, parentID string, path []string, targetMachineID string, spec TaskSpec, now time.Time) (Record, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	targetMachineID = strings.TrimSpace(targetMachineID)
	if targetMachineID == "" {
		return Record{}, fmt.Errorf("target machine id is required")
	}
	if err := ValidatePath(path, targetMachineID); err != nil {
		return Record{}, err
	}
	specHash, err := spec.Hash()
	if err != nil {
		return Record{}, err
	}
	sourceKey, err := SourceKey(sourceSessionID, sourceTurnID, parentID, targetMachineID, spec)
	if err != nil {
		return Record{}, err
	}
	id := DelegationID(sourceKey)
	hopBudget := MaxDelegationHops - len(appendClean(path, targetMachineID))
	if hopBudget < 0 {
		hopBudget = 0
	}
	return Record{
		Kind:            RequestKind,
		RecordID:        "rec_" + shortHashString(RequestKind+"\x00"+sourceKey, 32),
		DelegationID:    id,
		SourceKey:       sourceKey,
		SourceSessionID: strings.TrimSpace(sourceSessionID),
		SourceTurnID:    strings.TrimSpace(sourceTurnID),
		ParentID:        strings.TrimSpace(parentID),
		Path:            appendClean(path, targetMachineID),
		HopBudget:       hopBudget,
		MachineID:       targetMachineID,
		Spec:            spec,
		SpecHash:        specHash,
		CreatedAt:       now.UTC().Format(time.RFC3339Nano),
		ExpiresAt:       now.Add(DefaultDelegationTTL).UTC().Format(time.RFC3339Nano),
	}, nil
}

func NewClaimRecord(delegationID string, machineID string, workerInstanceID string, epoch int, now time.Time) (Record, error) {
	delegationID = strings.TrimSpace(delegationID)
	machineID = strings.TrimSpace(machineID)
	workerInstanceID = strings.TrimSpace(workerInstanceID)
	if delegationID == "" || machineID == "" || workerInstanceID == "" {
		return Record{}, fmt.Errorf("delegation id, machine id, and worker instance id are required")
	}
	if epoch <= 0 {
		epoch = 1
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	claimID := "claim_" + shortHashString(strings.Join([]string{delegationID, machineID, workerInstanceID, fmt.Sprint(epoch)}, "\x00"), 24)
	return Record{
		Kind:             ClaimKind,
		RecordID:         "rec_" + shortHashString(ClaimKind+"\x00"+claimID, 32),
		DelegationID:     delegationID,
		MachineID:        machineID,
		ClaimID:          claimID,
		ClaimEpoch:       epoch,
		WorkerInstanceID: workerInstanceID,
		CreatedAt:        now.UTC().Format(time.RFC3339Nano),
	}, nil
}

func NewStatusRecord(delegationID string, claim Record, status string, body string, now time.Time) (Record, error) {
	if claim.Kind != ClaimKind {
		return Record{}, fmt.Errorf("status record requires a claim")
	}
	status = strings.TrimSpace(status)
	if status == "" {
		status = StateRunning
	}
	if status != StateRunning && status != StateQuestion {
		return Record{}, fmt.Errorf("intermediate status must be running or question")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	payloadHash := shortHashString(status+"\x00"+body, 24)
	return Record{
		Kind:             StatusKind,
		RecordID:         "rec_" + shortHashString(strings.Join([]string{StatusKind, delegationID, claim.ClaimID, fmt.Sprint(claim.ClaimEpoch), payloadHash, now.UTC().Format(time.RFC3339Nano)}, "\x00"), 32),
		DelegationID:     strings.TrimSpace(delegationID),
		MachineID:        claim.MachineID,
		ClaimID:          claim.ClaimID,
		ClaimEpoch:       claim.ClaimEpoch,
		WorkerInstanceID: claim.WorkerInstanceID,
		PayloadHash:      payloadHash,
		Status:           status,
		Body:             body,
		CreatedAt:        now.UTC().Format(time.RFC3339Nano),
	}, nil
}

func NewQuestionRecord(delegationID string, claim Record, body string, now time.Time) (Record, error) {
	return NewStatusRecord(delegationID, claim, StateQuestion, body, now)
}

func NewResultRecord(delegationID string, claim Record, status string, body string, sequence int, now time.Time) (Record, error) {
	if claim.Kind != ClaimKind {
		return Record{}, fmt.Errorf("result record requires a claim")
	}
	status = strings.TrimSpace(status)
	if status == "" {
		status = StateComplete
	}
	if status != StateComplete && status != StateBlocked && status != StateReuseRejected {
		return Record{}, fmt.Errorf("terminal result status must be complete, blocked, or reuse_rejected")
	}
	if sequence <= 0 {
		sequence = 1
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	payloadHash := shortHashString(status+"\x00"+body, 24)
	return Record{
		Kind:             ResultKind,
		RecordID:         "rec_" + shortHashString(strings.Join([]string{ResultKind, delegationID, claim.ClaimID, fmt.Sprint(claim.ClaimEpoch), fmt.Sprint(sequence), payloadHash}, "\x00"), 32),
		DelegationID:     strings.TrimSpace(delegationID),
		MachineID:        claim.MachineID,
		ClaimID:          claim.ClaimID,
		ClaimEpoch:       claim.ClaimEpoch,
		WorkerInstanceID: claim.WorkerInstanceID,
		PayloadHash:      payloadHash,
		ResultSequence:   sequence,
		Status:           status,
		Body:             body,
		CreatedAt:        now.UTC().Format(time.RFC3339Nano),
	}, nil
}

func NewTombstoneRecord(delegationID string, reason string, now time.Time) Record {
	delegationID = strings.TrimSpace(delegationID)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return Record{
		Kind:         TombstoneKind,
		RecordID:     "rec_" + shortHashString(TombstoneKind+"\x00"+delegationID+"\x00"+now.UTC().Format(time.RFC3339Nano), 32),
		DelegationID: delegationID,
		Reason:       strings.TrimSpace(reason),
		Status:       StateCanceled,
		CreatedAt:    now.UTC().Format(time.RFC3339Nano),
	}
}

func Reduce(records []Record, now time.Time) State {
	filtered := append([]Record(nil), records...)
	sort.SliceStable(filtered, func(i, j int) bool {
		return recordBefore(filtered[i], filtered[j])
	})
	state := State{Status: StateOpen}
	var winner *Record
	var terminal *Record
	var tombstone *Record
	var request *Record
	var statuses []Record
	for _, rec := range filtered {
		if state.DelegationID == "" && strings.TrimSpace(rec.DelegationID) != "" {
			state.DelegationID = rec.DelegationID
		}
		switch rec.Kind {
		case RequestKind:
			if request == nil {
				cp := rec
				request = &cp
				continue
			}
			if rec.SourceKey == request.SourceKey && rec.SpecHash == request.SpecHash && rec.MachineID == request.MachineID {
				state.IgnoredRecordIDs = append(state.IgnoredRecordIDs, rec.RecordID)
			} else {
				state.ConflictRecordIDs = append(state.ConflictRecordIDs, rec.RecordID)
			}
		case ClaimKind:
			if tombstone != nil || terminal != nil {
				state.IgnoredRecordIDs = append(state.IgnoredRecordIDs, rec.RecordID)
				continue
			}
			if winner == nil || claimBefore(rec, *winner) {
				if winner != nil {
					state.ConflictRecordIDs = append(state.ConflictRecordIDs, winner.RecordID)
				}
				cp := rec
				winner = &cp
			} else if sameClaim(rec, *winner) {
				state.IgnoredRecordIDs = append(state.IgnoredRecordIDs, rec.RecordID)
			} else {
				state.ConflictRecordIDs = append(state.ConflictRecordIDs, rec.RecordID)
			}
		case StatusKind:
			if winner == nil || !matchesClaim(rec, *winner) || terminal != nil || tombstone != nil {
				state.IgnoredRecordIDs = append(state.IgnoredRecordIDs, rec.RecordID)
			} else {
				statuses = append(statuses, rec)
			}
		case ResultKind:
			if tombstone != nil {
				state.IgnoredRecordIDs = append(state.IgnoredRecordIDs, rec.RecordID)
				continue
			}
			if winner == nil || !matchesClaim(rec, *winner) {
				state.ConflictRecordIDs = append(state.ConflictRecordIDs, rec.RecordID)
				continue
			}
			if terminal == nil || rec.ResultSequence > terminal.ResultSequence || (rec.ResultSequence == terminal.ResultSequence && recordBefore(rec, *terminal)) {
				if terminal != nil && rec.PayloadHash != terminal.PayloadHash {
					state.ConflictRecordIDs = append(state.ConflictRecordIDs, terminal.RecordID)
				}
				cp := rec
				terminal = &cp
			} else if rec.PayloadHash == terminal.PayloadHash {
				state.IgnoredRecordIDs = append(state.IgnoredRecordIDs, rec.RecordID)
			} else {
				state.ConflictRecordIDs = append(state.ConflictRecordIDs, rec.RecordID)
			}
		case TombstoneKind:
			if terminal != nil {
				state.IgnoredRecordIDs = append(state.IgnoredRecordIDs, rec.RecordID)
				continue
			}
			if tombstone == nil {
				cp := rec
				tombstone = &cp
			} else {
				state.IgnoredRecordIDs = append(state.IgnoredRecordIDs, rec.RecordID)
			}
		default:
			state.IgnoredRecordIDs = append(state.IgnoredRecordIDs, rec.RecordID)
		}
	}
	state.Request = request
	state.WinningClaim = winner
	state.StatusRecords = statuses
	state.Terminal = terminal
	switch {
	case tombstone != nil:
		state.Terminal = tombstone
		state.Status = StateCanceled
	case terminal != nil:
		state.Status = terminal.Status
	case request != nil && requestExpired(*request, now):
		state.Status = StateExpired
		state.Expired = true
	case winner != nil && len(statuses) > 0:
		state.Status = strings.TrimSpace(statuses[len(statuses)-1].Status)
		if state.Status == "" {
			state.Status = StateClaimed
		}
	case winner != nil:
		state.Status = StateClaimed
	case request != nil:
		state.Status = StateOpen
	default:
		state.Status = StateConflict
	}
	if len(state.ConflictRecordIDs) > 0 && winner == nil && terminal == nil && tombstone == nil && state.Status != StateComplete && state.Status != StateBlocked && state.Status != StateCanceled && state.Status != StateReuseRejected {
		state.Status = StateConflict
	}
	sort.Strings(state.IgnoredRecordIDs)
	sort.Strings(state.ConflictRecordIDs)
	return state
}

func ValidatePath(path []string, nextMachineID string) error {
	nextMachineID = strings.TrimSpace(nextMachineID)
	seen := map[string]bool{}
	cleaned := 0
	for _, item := range path {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		cleaned++
		if seen[item] {
			return fmt.Errorf("delegation path already contains duplicate machine %q", item)
		}
		seen[item] = true
	}
	if nextMachineID != "" && seen[nextMachineID] {
		return fmt.Errorf("delegation loop rejected for machine %q", nextMachineID)
	}
	if cleaned >= MaxDelegationHops {
		return fmt.Errorf("delegation hop limit exceeded")
	}
	return nil
}

func terminalOrExpiredState(state State) bool {
	switch state.Status {
	case StateComplete, StateBlocked, StateCanceled, StateExpired, StateConflict, StateReuseRejected:
		return true
	default:
		return false
	}
}

func terminalExecutionStatus(status string) bool {
	switch status {
	case StateComplete, StateBlocked, StateCanceled, StateExpired, StateConflict, StateReuseRejected:
		return true
	default:
		return false
	}
}

func stateTime(state State) time.Time {
	if state.Terminal != nil {
		if t := parseRecordTime(state.Terminal.CreatedAt); !t.IsZero() {
			return t
		}
	}
	if state.Request != nil {
		if state.Status == StateExpired {
			if t := parseRecordTime(state.Request.ExpiresAt); !t.IsZero() {
				return t
			}
		}
		if t := parseRecordTime(state.Request.CreatedAt); !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

func pruneOutboxRecord(record OutboxRecord, cutoff time.Time) bool {
	if record.Status != OutboxVisible && record.Status != OutboxFailed {
		return false
	}
	updated := parseRecordTime(record.UpdatedAt)
	return !updated.IsZero() && updated.Before(cutoff)
}

func appendClean(path []string, next string) []string {
	out := make([]string, 0, len(path)+1)
	for _, item := range path {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	next = strings.TrimSpace(next)
	if next != "" {
		out = append(out, next)
	}
	return out
}

func requestExpired(rec Record, now time.Time) bool {
	if now.IsZero() || strings.TrimSpace(rec.ExpiresAt) == "" {
		return false
	}
	expires, err := time.Parse(time.RFC3339Nano, rec.ExpiresAt)
	if err != nil {
		return false
	}
	return now.After(expires)
}

func matchesClaim(rec Record, claim Record) bool {
	return rec.ClaimID == claim.ClaimID &&
		rec.ClaimEpoch == claim.ClaimEpoch &&
		rec.WorkerInstanceID == claim.WorkerInstanceID &&
		rec.MachineID == claim.MachineID
}

func sameClaim(a Record, b Record) bool {
	return a.ClaimID == b.ClaimID &&
		a.ClaimEpoch == b.ClaimEpoch &&
		a.WorkerInstanceID == b.WorkerInstanceID &&
		a.MachineID == b.MachineID
}

func claimBefore(a Record, b Record) bool {
	if a.ClaimEpoch != b.ClaimEpoch {
		return a.ClaimEpoch < b.ClaimEpoch
	}
	return recordBefore(a, b)
}

func recordBefore(a Record, b Record) bool {
	at := parseRecordTime(a.CreatedAt)
	bt := parseRecordTime(b.CreatedAt)
	if !at.Equal(bt) {
		return at.Before(bt)
	}
	if ak, bk := recordKindRank(a.Kind), recordKindRank(b.Kind); ak != bk {
		return ak < bk
	}
	return a.RecordID < b.RecordID
}

func recordKindRank(kind string) int {
	switch kind {
	case RequestKind:
		return 10
	case ClaimKind:
		return 20
	case StatusKind:
		return 30
	case ResultKind:
		return 40
	case TombstoneKind:
		return 50
	default:
		return 100
	}
}

func parseRecordTime(value string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	return t
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func truncateRunes(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func shortHashString(value string, n int) string {
	return shortHashBytes([]byte(value), n)
}

func shortHashBytes(value []byte, n int) string {
	sum := sha256.Sum256(value)
	encoded := hex.EncodeToString(sum[:])
	if n > 0 && n < len(encoded) {
		return encoded[:n]
	}
	return encoded
}

func runeLen(value string) int {
	return len([]rune(value))
}
