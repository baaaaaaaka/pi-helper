package delegation

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	RequestKind   = "pih.delegation.request.v1"
	ClaimKind     = "pih.delegation.claim.v1"
	StatusKind    = "pih.delegation.status.v1"
	ResultKind    = "pih.delegation.result.v1"
	TombstoneKind = "pih.delegation.tombstone.v1"

	StateOpen          = "open"
	StateClaimed       = "claimed"
	StateRunning       = "running"
	StateComplete      = "complete"
	StateBlocked       = "blocked"
	StateCanceled      = "canceled"
	StateExpired       = "expired"
	StateConflict      = "conflict"
	StateQuestion      = "question"
	StateReuseRejected = "reuse_rejected"

	ActionStart         = "start"
	ActionAskUser       = "ask_user"
	ActionDoNotDelegate = "do_not_delegate"

	OutboxPending = "pending"
	OutboxSent    = "sent"
	OutboxVisible = "visible"
	OutboxFailed  = "failed"
	// OutboxUnknown means that a POST crossed the Graph boundary but its
	// outcome could not be established. It is intentionally non-retryable:
	// replaying it automatically could duplicate a record that Graph accepted.
	OutboxUnknown = "unknown"

	ThreadPolicyNew   = "new"
	ThreadPolicyReuse = "reuse"

	RemoteThreadStateIdle   = "idle"
	RemoteThreadStateActive = "active"
	RemoteThreadStateClosed = "closed"
	RemoteThreadStateStale  = "stale"

	MaxTaskTitleRunes           = 160
	MaxTaskObjectiveRunes       = 8000
	MaxTaskListItems            = 16
	MaxTaskListItemRunes        = 512
	MaxArtifactRefs             = 16
	MaxArtifactPathRunes        = 512
	MaxRemoteThreadSummaryRunes = 1200
	MaxRemoteThreadTitleRunes   = 160
	MaxDelegationHops           = 2
	DefaultDelegationTTL        = 2 * time.Hour
	DefaultCandidateTokenTTL    = 15 * time.Minute
	DefaultThreadTokenTTL       = 15 * time.Minute
	DefaultStoreRetention       = 24 * time.Hour
)

type TaskSpec struct {
	Title          string        `json:"title,omitempty"`
	Objective      string        `json:"objective"`
	Constraints    []string      `json:"constraints,omitempty"`
	AllowedActions []string      `json:"allowed_actions,omitempty"`
	Context        []string      `json:"context,omitempty"`
	ArtifactRefs   []ArtifactRef `json:"artifact_refs,omitempty"`
	TimeoutSeconds int           `json:"timeout_seconds,omitempty"`
}

type ArtifactRef struct {
	Kind string `json:"kind,omitempty"`
	Name string `json:"name,omitempty"`
	Path string `json:"path,omitempty"`
	Hash string `json:"hash,omitempty"`
}

type CandidateTokenPayload struct {
	MachineID             string   `json:"machine_id"`
	RegistryGeneration    string   `json:"registry_generation,omitempty"`
	CardRevision          int      `json:"card_revision,omitempty"`
	CapabilityFingerprint string   `json:"capability_fingerprint,omitempty"`
	ProtocolVersions      []string `json:"protocol_versions,omitempty"`
	InboxRef              string   `json:"inbox_ref,omitempty"`
	InboxGeneration       string   `json:"inbox_generation,omitempty"`
	ObservedAt            string   `json:"observed_at"`
	ValidUntil            string   `json:"valid_until"`
}

type ThreadTokenPayload struct {
	Policy               string `json:"policy"`
	ThreadID             string `json:"thread_id,omitempty"`
	MachineID            string `json:"machine_id"`
	SourceSessionID      string `json:"source_session_id,omitempty"`
	WorkspaceFingerprint string `json:"workspace_fingerprint,omitempty"`
	InboxRef             string `json:"inbox_ref,omitempty"`
	InboxGeneration      string `json:"inbox_generation,omitempty"`
	ThreadGeneration     string `json:"thread_generation,omitempty"`
	SummaryHash          string `json:"summary_hash,omitempty"`
	ObservedAt           string `json:"observed_at"`
	ValidUntil           string `json:"valid_until"`
}

type Candidate struct {
	MachineID             string                  `json:"machine_id"`
	InstanceID            string                  `json:"instance_id,omitempty"`
	Label                 string                  `json:"label,omitempty"`
	HostLabel             string                  `json:"host_label,omitempty"`
	Aliases               []string                `json:"aliases,omitempty"`
	State                 string                  `json:"state"`
	Accepting             bool                    `json:"accepting"`
	InboxRef              string                  `json:"inbox_ref,omitempty"`
	InboxGeneration       string                  `json:"inbox_generation,omitempty"`
	RegistryGeneration    string                  `json:"registry_generation,omitempty"`
	CardRevision          int                     `json:"card_revision,omitempty"`
	CapabilityFingerprint string                  `json:"capability_fingerprint,omitempty"`
	Capabilities          []string                `json:"capabilities,omitempty"`
	Skills                []string                `json:"skills,omitempty"`
	ProtocolVersions      []string                `json:"protocol_versions,omitempty"`
	Confidence            float64                 `json:"confidence"`
	MatchedReasons        []string                `json:"matched_reasons,omitempty"`
	NotStartableReasons   []string                `json:"not_startable_reasons,omitempty"`
	CandidateToken        string                  `json:"candidate_token,omitempty"`
	NewThreadToken        string                  `json:"new_thread_token,omitempty"`
	ThreadCandidates      []RemoteThreadCandidate `json:"thread_candidates,omitempty"`
	ValidUntil            string                  `json:"valid_until,omitempty"`
}

type RemoteThreadCandidate struct {
	ThreadID             string   `json:"thread_id"`
	MachineID            string   `json:"machine_id"`
	Title                string   `json:"title,omitempty"`
	Summary              string   `json:"summary,omitempty"`
	LastResultSummary    string   `json:"last_result_summary,omitempty"`
	WorkspaceFingerprint string   `json:"workspace_fingerprint,omitempty"`
	SourceSessionID      string   `json:"source_session_id,omitempty"`
	State                string   `json:"state"`
	LastUsedAt           string   `json:"last_used_at,omitempty"`
	ReuseConfidence      float64  `json:"reuse_confidence,omitempty"`
	ReuseReasons         []string `json:"reuse_reasons,omitempty"`
	ThreadToken          string   `json:"thread_token,omitempty"`
	ValidUntil           string   `json:"valid_until,omitempty"`
}

type ResolveResult struct {
	Action              string                  `json:"action"`
	Reason              string                  `json:"reason"`
	Query               string                  `json:"query,omitempty"`
	CandidateToken      string                  `json:"candidate_token,omitempty"`
	NewThreadToken      string                  `json:"new_thread_token,omitempty"`
	ThreadCandidates    []RemoteThreadCandidate `json:"thread_candidates,omitempty"`
	ValidUntil          string                  `json:"valid_until,omitempty"`
	Candidates          []Candidate             `json:"candidates,omitempty"`
	NotStartableReasons []string                `json:"not_startable_reasons,omitempty"`
}

type Record struct {
	Kind              string        `json:"kind"`
	RecordID          string        `json:"record_id"`
	DelegationID      string        `json:"delegation_id"`
	SourceKey         string        `json:"source_key,omitempty"`
	SourceSessionID   string        `json:"source_session_id,omitempty"`
	SourceTurnID      string        `json:"source_turn_id,omitempty"`
	ParentID          string        `json:"parent_id,omitempty"`
	Path              []string      `json:"path,omitempty"`
	HopBudget         int           `json:"hop_budget,omitempty"`
	MachineID         string        `json:"machine_id,omitempty"`
	InboxRef          string        `json:"inbox_ref,omitempty"`
	InboxGeneration   string        `json:"inbox_generation,omitempty"`
	RemoteThreadID    string        `json:"remote_thread_id,omitempty"`
	ThreadPolicy      string        `json:"thread_policy,omitempty"`
	ThreadGeneration  string        `json:"thread_generation,omitempty"`
	ThreadSummaryHash string        `json:"thread_summary_hash,omitempty"`
	ClaimID           string        `json:"claim_id,omitempty"`
	ClaimEpoch        int           `json:"claim_epoch,omitempty"`
	WorkerInstanceID  string        `json:"worker_instance_id,omitempty"`
	PayloadHash       string        `json:"payload_hash,omitempty"`
	ResultSequence    int           `json:"result_sequence,omitempty"`
	Status            string        `json:"status,omitempty"`
	Reason            string        `json:"reason,omitempty"`
	Body              string        `json:"body,omitempty"`
	Spec              TaskSpec      `json:"spec,omitempty"`
	SpecHash          string        `json:"spec_hash,omitempty"`
	ThreadUpdate      *ThreadUpdate `json:"thread_update,omitempty"`
	CreatedAt         string        `json:"created_at"`
	ExpiresAt         string        `json:"expires_at,omitempty"`
}

type ThreadUpdate struct {
	Title             string `json:"title,omitempty"`
	Summary           string `json:"summary,omitempty"`
	SummaryDelta      string `json:"summary_delta,omitempty"`
	LastResultSummary string `json:"last_result_summary,omitempty"`
	NextStepHint      string `json:"next_step_hint,omitempty"`
}

type State struct {
	DelegationID      string   `json:"delegation_id"`
	Status            string   `json:"status"`
	Request           *Record  `json:"request,omitempty"`
	WinningClaim      *Record  `json:"winning_claim,omitempty"`
	StatusRecords     []Record `json:"status_records,omitempty"`
	Terminal          *Record  `json:"terminal,omitempty"`
	IgnoredRecordIDs  []string `json:"ignored_record_ids,omitempty"`
	ConflictRecordIDs []string `json:"conflict_record_ids,omitempty"`
	Expired           bool     `json:"expired,omitempty"`
}

type Route struct {
	DelegationID     string `json:"delegation_id"`
	SourceKey        string `json:"source_key,omitempty"`
	MachineID        string `json:"machine_id"`
	InboxRef         string `json:"inbox_ref"`
	InboxGeneration  string `json:"inbox_generation,omitempty"`
	RemoteThreadID   string `json:"remote_thread_id,omitempty"`
	ThreadPolicy     string `json:"thread_policy,omitempty"`
	ThreadGeneration string `json:"thread_generation,omitempty"`
	CreatedAt        string `json:"created_at,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

type RemoteThread struct {
	ThreadID             string `json:"thread_id"`
	MachineID            string `json:"machine_id"`
	SourceSessionID      string `json:"source_session_id,omitempty"`
	WorkspaceFingerprint string `json:"workspace_fingerprint,omitempty"`
	ModelProfile         string `json:"model_profile,omitempty"`
	ProtocolVersion      string `json:"protocol_version,omitempty"`
	Title                string `json:"title,omitempty"`
	Summary              string `json:"summary,omitempty"`
	LastResultSummary    string `json:"last_result_summary,omitempty"`
	State                string `json:"state"`
	ActiveDelegationID   string `json:"active_delegation_id,omitempty"`
	Generation           string `json:"generation,omitempty"`
	SummaryHash          string `json:"summary_hash,omitempty"`
	LastTerminalRecordID string `json:"last_terminal_record_id,omitempty"`
	CreatedAt            string `json:"created_at,omitempty"`
	UpdatedAt            string `json:"updated_at,omitempty"`
	LastUsedAt           string `json:"last_used_at,omitempty"`
	ExpiresAt            string `json:"expires_at,omitempty"`
}

type ExecutionFence struct {
	DelegationID     string `json:"delegation_id"`
	ClaimID          string `json:"claim_id"`
	ClaimEpoch       int    `json:"claim_epoch"`
	WorkerInstanceID string `json:"worker_instance_id"`
	MachineID        string `json:"machine_id"`
	Status           string `json:"status"`
	StartedAt        string `json:"started_at,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

type OutboxRecord struct {
	RecordID     string `json:"record_id"`
	DelegationID string `json:"delegation_id,omitempty"`
	ChatID       string `json:"chat_id,omitempty"`
	InboxRef     string `json:"inbox_ref,omitempty"`
	Status       string `json:"status"`
	MessageID    string `json:"message_id,omitempty"`
	Attempts     int    `json:"attempts,omitempty"`
	Error        string `json:"error,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

type InboxCursor struct {
	ChatID            string `json:"chat_id"`
	LastHeadMessageID string `json:"last_head_message_id,omitempty"`
	// ContinuationPath is a provider-issued page boundary for a bounded inbox
	// drain. It is only an observation cursor; it never authorizes a send. A
	// non-empty value means the previous scan completed its durable handling for
	// the pages it read but intentionally has not advanced LastHeadMessageID
	// past the unconsumed tail.
	ContinuationPath string `json:"continuation_path,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

type InboxBackoff struct {
	ChatID       string `json:"chat_id"`
	BlockedUntil string `json:"blocked_until,omitempty"`
	Reason       string `json:"reason,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

func (s TaskSpec) Validate() error {
	if strings.TrimSpace(s.Objective) == "" {
		return fmt.Errorf("task objective is required")
	}
	if runeLen(s.Title) > MaxTaskTitleRunes {
		return fmt.Errorf("task title is too long")
	}
	if runeLen(s.Objective) > MaxTaskObjectiveRunes {
		return fmt.Errorf("task objective is too long")
	}
	for label, values := range map[string][]string{
		"constraints":     s.Constraints,
		"allowed_actions": s.AllowedActions,
		"context":         s.Context,
	} {
		if len(values) > MaxTaskListItems {
			return fmt.Errorf("%s has too many items", label)
		}
		for _, value := range values {
			if runeLen(value) > MaxTaskListItemRunes {
				return fmt.Errorf("%s item is too long", label)
			}
		}
	}
	if len(s.ArtifactRefs) > MaxArtifactRefs {
		return fmt.Errorf("artifact_refs has too many items")
	}
	for _, ref := range s.ArtifactRefs {
		if runeLen(ref.Path) > MaxArtifactPathRunes || runeLen(ref.Name) > MaxTaskListItemRunes || runeLen(ref.Hash) > MaxTaskListItemRunes {
			return fmt.Errorf("artifact_refs item is too long")
		}
	}
	if s.TimeoutSeconds < 0 || s.TimeoutSeconds > int((24*time.Hour).Seconds()) {
		return fmt.Errorf("timeout_seconds is out of range")
	}
	return nil
}

func (s TaskSpec) Hash() (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return shortHashBytes(raw, 24), nil
}

func EncodeCandidateToken(payload CandidateTokenPayload) (string, error) {
	payload.MachineID = strings.TrimSpace(payload.MachineID)
	if payload.MachineID == "" {
		return "", fmt.Errorf("candidate machine_id is required")
	}
	if strings.TrimSpace(payload.ObservedAt) == "" || strings.TrimSpace(payload.ValidUntil) == "" {
		return "", fmt.Errorf("candidate token times are required")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func DecodeCandidateToken(token string, now time.Time) (CandidateTokenPayload, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil {
		return CandidateTokenPayload{}, fmt.Errorf("decode candidate token: %w", err)
	}
	var payload CandidateTokenPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return CandidateTokenPayload{}, fmt.Errorf("parse candidate token: %w", err)
	}
	if strings.TrimSpace(payload.MachineID) == "" {
		return CandidateTokenPayload{}, fmt.Errorf("candidate token missing machine_id")
	}
	validUntil, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(payload.ValidUntil))
	if err != nil {
		return CandidateTokenPayload{}, fmt.Errorf("candidate token valid_until is invalid: %w", err)
	}
	if !now.IsZero() && now.After(validUntil) {
		return CandidateTokenPayload{}, fmt.Errorf("candidate token expired")
	}
	return payload, nil
}

func NewCandidateToken(machineID string, now time.Time, ttl time.Duration) (string, string, error) {
	return NewCandidateTokenForCandidate(Candidate{MachineID: machineID}, now, ttl)
}

func NewCandidateTokenForCandidate(candidate Candidate, now time.Time, ttl time.Duration) (string, string, error) {
	if ttl <= 0 {
		ttl = DefaultCandidateTokenTTL
	}
	payload := CandidateTokenPayload{
		MachineID:             strings.TrimSpace(candidate.MachineID),
		RegistryGeneration:    strings.TrimSpace(candidate.RegistryGeneration),
		CardRevision:          candidate.CardRevision,
		CapabilityFingerprint: strings.TrimSpace(candidate.CapabilityFingerprint),
		ProtocolVersions:      append([]string(nil), candidate.ProtocolVersions...),
		InboxRef:              strings.TrimSpace(candidate.InboxRef),
		InboxGeneration:       strings.TrimSpace(candidate.InboxGeneration),
		ObservedAt:            now.UTC().Format(time.RFC3339Nano),
		ValidUntil:            now.Add(ttl).UTC().Format(time.RFC3339Nano),
	}
	token, err := EncodeCandidateToken(payload)
	return token, payload.ValidUntil, err
}

func EncodeThreadToken(payload ThreadTokenPayload) (string, error) {
	payload.Policy = strings.TrimSpace(payload.Policy)
	payload.MachineID = strings.TrimSpace(payload.MachineID)
	payload.ThreadID = strings.TrimSpace(payload.ThreadID)
	if payload.Policy != ThreadPolicyNew && payload.Policy != ThreadPolicyReuse {
		return "", fmt.Errorf("thread token policy must be new or reuse")
	}
	if payload.MachineID == "" {
		return "", fmt.Errorf("thread token machine_id is required")
	}
	if payload.Policy == ThreadPolicyReuse && payload.ThreadID == "" {
		return "", fmt.Errorf("reuse thread token requires thread_id")
	}
	if strings.TrimSpace(payload.ObservedAt) == "" || strings.TrimSpace(payload.ValidUntil) == "" {
		return "", fmt.Errorf("thread token times are required")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func DecodeThreadToken(token string, now time.Time) (ThreadTokenPayload, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil {
		return ThreadTokenPayload{}, fmt.Errorf("decode thread token: %w", err)
	}
	var payload ThreadTokenPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ThreadTokenPayload{}, fmt.Errorf("parse thread token: %w", err)
	}
	if strings.TrimSpace(payload.MachineID) == "" {
		return ThreadTokenPayload{}, fmt.Errorf("thread token missing machine_id")
	}
	if payload.Policy != ThreadPolicyNew && payload.Policy != ThreadPolicyReuse {
		return ThreadTokenPayload{}, fmt.Errorf("thread token policy must be new or reuse")
	}
	if payload.Policy == ThreadPolicyReuse && strings.TrimSpace(payload.ThreadID) == "" {
		return ThreadTokenPayload{}, fmt.Errorf("reuse thread token missing thread_id")
	}
	validUntil, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(payload.ValidUntil))
	if err != nil {
		return ThreadTokenPayload{}, fmt.Errorf("thread token valid_until is invalid: %w", err)
	}
	if !now.IsZero() && now.After(validUntil) {
		return ThreadTokenPayload{}, fmt.Errorf("thread token expired")
	}
	return payload, nil
}

func NewThreadTokenForCandidate(candidate Candidate, sourceSessionID string, workspaceFingerprint string, now time.Time, ttl time.Duration) (string, ThreadTokenPayload, error) {
	if ttl <= 0 {
		ttl = DefaultThreadTokenTTL
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	threadID := NewRemoteThreadID(sourceSessionID, candidate.MachineID, workspaceFingerprint, now)
	payload := ThreadTokenPayload{
		Policy:               ThreadPolicyNew,
		ThreadID:             threadID,
		MachineID:            strings.TrimSpace(candidate.MachineID),
		SourceSessionID:      strings.TrimSpace(sourceSessionID),
		WorkspaceFingerprint: strings.TrimSpace(workspaceFingerprint),
		InboxRef:             strings.TrimSpace(candidate.InboxRef),
		InboxGeneration:      strings.TrimSpace(candidate.InboxGeneration),
		ThreadGeneration:     NewThreadGeneration(threadID, now),
		ObservedAt:           now.UTC().Format(time.RFC3339Nano),
		ValidUntil:           now.Add(ttl).UTC().Format(time.RFC3339Nano),
	}
	token, err := EncodeThreadToken(payload)
	return token, payload, err
}

func NewThreadTokenForThread(thread RemoteThread, now time.Time, ttl time.Duration) (string, ThreadTokenPayload, error) {
	if ttl <= 0 {
		ttl = DefaultThreadTokenTTL
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	payload := ThreadTokenPayload{
		Policy:               ThreadPolicyReuse,
		ThreadID:             strings.TrimSpace(thread.ThreadID),
		MachineID:            strings.TrimSpace(thread.MachineID),
		SourceSessionID:      strings.TrimSpace(thread.SourceSessionID),
		WorkspaceFingerprint: strings.TrimSpace(thread.WorkspaceFingerprint),
		ThreadGeneration:     strings.TrimSpace(thread.Generation),
		SummaryHash:          strings.TrimSpace(thread.SummaryHash),
		ObservedAt:           now.UTC().Format(time.RFC3339Nano),
		ValidUntil:           now.Add(ttl).UTC().Format(time.RFC3339Nano),
	}
	token, err := EncodeThreadToken(payload)
	return token, payload, err
}

func NewRemoteThreadID(sourceSessionID string, machineID string, workspaceFingerprint string, now time.Time) string {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	parts := []string{
		strings.TrimSpace(sourceSessionID),
		strings.TrimSpace(machineID),
		strings.TrimSpace(workspaceFingerprint),
		now.UTC().Format(time.RFC3339Nano),
	}
	return "rth_" + shortHashString(strings.Join(parts, "\x00"), 32)
}

func NewThreadGeneration(threadID string, now time.Time) string {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return "gen_" + shortHashString(strings.TrimSpace(threadID)+"\x00"+now.UTC().Format(time.RFC3339Nano), 16)
}

func ThreadSummaryHash(title string, summary string, lastResult string) string {
	return shortHashString(strings.Join([]string{strings.TrimSpace(title), strings.TrimSpace(summary), strings.TrimSpace(lastResult)}, "\x00"), 24)
}

func BindRequestToCandidate(record Record, payload CandidateTokenPayload) Record {
	record.InboxRef = strings.TrimSpace(payload.InboxRef)
	record.InboxGeneration = strings.TrimSpace(payload.InboxGeneration)
	return record
}

func BindRequestToThread(record Record, payload ThreadTokenPayload) Record {
	record.RemoteThreadID = strings.TrimSpace(payload.ThreadID)
	record.ThreadPolicy = strings.TrimSpace(payload.Policy)
	record.ThreadGeneration = strings.TrimSpace(payload.ThreadGeneration)
	record.ThreadSummaryHash = strings.TrimSpace(payload.SummaryHash)
	return record
}

func normalizeRemoteThread(thread, existing RemoteThread) RemoteThread {
	thread.ThreadID = strings.TrimSpace(thread.ThreadID)
	if strings.TrimSpace(thread.State) == "" {
		thread.State = RemoteThreadStateIdle
	}
	thread.Title = truncateRunes(strings.TrimSpace(thread.Title), MaxRemoteThreadTitleRunes)
	thread.Summary = truncateRunes(strings.TrimSpace(thread.Summary), MaxRemoteThreadSummaryRunes)
	thread.LastResultSummary = truncateRunes(strings.TrimSpace(thread.LastResultSummary), MaxRemoteThreadSummaryRunes)
	if strings.TrimSpace(thread.CreatedAt) == "" {
		thread.CreatedAt = existing.CreatedAt
	}
	if strings.TrimSpace(thread.Generation) == "" {
		thread.Generation = existing.Generation
	}
	if strings.TrimSpace(thread.SummaryHash) == "" {
		thread.SummaryHash = ThreadSummaryHash(thread.Title, thread.Summary, thread.LastResultSummary)
	}
	return thread
}
