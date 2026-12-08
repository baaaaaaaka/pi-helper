package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/delegation"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/machineregistry"
)

type delegateStartResult struct {
	DelegationID   string           `json:"delegation_id"`
	Status         string           `json:"status"`
	MachineID      string           `json:"machine_id"`
	RemoteThreadID string           `json:"remote_thread_id,omitempty"`
	ThreadPolicy   string           `json:"thread_policy,omitempty"`
	Idempotent     bool             `json:"idempotent"`
	State          delegation.State `json:"state"`
	StorePath      string           `json:"store_path,omitempty"`
	Transport      string           `json:"transport"`
}

func runDelegateResolve(opts *delegateOptions) (delegation.ResolveResult, error) {
	now := opts.now().UTC()
	candidates, err := loadDelegateCandidates(opts)
	if err != nil {
		return delegation.ResolveResult{}, err
	}
	path, err := delegateRouteStorePath(opts)
	if err != nil {
		return delegation.ResolveResult{}, err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return delegation.ResolveResult{}, err
	}
	defer closeDB()
	query := strings.TrimSpace(opts.query)
	for i := range candidates {
		if err := prepareDelegateCandidate(opts, db, query, &candidates[i], now); err != nil {
			return delegation.ResolveResult{}, err
		}
	}
	sortCandidates(candidates)
	return resolveDelegateAction(query, candidates), nil
}

const delegateThreadLimit = 3

func prepareDelegateCandidate(opts *delegateOptions, db *delegation.WorkerDB, query string, candidate *delegation.Candidate, now time.Time) error {
	scoreCandidate(query, candidate)
	if candidate.State == "" {
		candidate.State = "unknown"
	}
	if candidate.State != "online" {
		candidate.NotStartableReasons = appendMissing(candidate.NotStartableReasons, "machine is not online")
	}
	if !candidate.Accepting {
		candidate.NotStartableReasons = appendMissing(candidate.NotStartableReasons, "machine is not accepting delegation")
	}
	if candidate.State != "online" || !candidate.Accepting || candidate.CandidateToken != "" {
		return nil
	}
	token, validUntil, err := delegation.NewCandidateTokenForCandidate(*candidate, now, delegation.DefaultCandidateTokenTTL)
	if err != nil {
		candidate.NotStartableReasons = append(candidate.NotStartableReasons, err.Error())
	} else {
		candidate.CandidateToken = token
		candidate.ValidUntil = validUntil
	}
	threadToken, _, err := delegation.NewThreadTokenForCandidate(*candidate, opts.sourceSession, opts.workspaceFingerprint, now, delegation.DefaultThreadTokenTTL)
	if err != nil {
		candidate.NotStartableReasons = append(candidate.NotStartableReasons, err.Error())
	} else {
		candidate.NewThreadToken = threadToken
	}
	threads, err := db.ReusableThreads(opts.context(), candidate.MachineID, opts.sourceSession, opts.workspaceFingerprint, now, delegateThreadLimit)
	if err != nil {
		return err
	}
	candidate.ThreadCandidates = reusableThreadCandidates(threads, *candidate, opts, now, delegateThreadLimit)
	return nil
}

func resolveDelegateAction(query string, candidates []delegation.Candidate) delegation.ResolveResult {
	startable := make([]delegation.Candidate, 0, len(candidates))
	available := make([]delegation.Candidate, 0, len(candidates))
	var reasons []string
	for _, candidate := range candidates {
		if candidate.State == "online" && candidate.Accepting && candidate.CandidateToken != "" {
			available = append(available, candidate)
			if candidate.Confidence >= 0.8 {
				startable = append(startable, candidate)
			}
		} else if len(candidate.NotStartableReasons) > 0 {
			reasons = append(reasons, candidate.MachineID+": "+strings.Join(candidate.NotStartableReasons, "; "))
		}
	}
	result := delegation.ResolveResult{Query: query, Candidates: candidates}
	switch len(startable) {
	case 0:
		if len(available) > 0 {
			result.Action = delegation.ActionAskUser
			result.Reason = "online_candidates_available_no_confident_match"
		} else {
			result.Action = delegation.ActionDoNotDelegate
			result.Reason = "no_online_matching_candidate"
			result.NotStartableReasons = reasons
		}
	case 1:
		result.Action = delegation.ActionStart
		result.Reason = "single_online_matching_candidate"
		result.CandidateToken = startable[0].CandidateToken
		result.NewThreadToken = startable[0].NewThreadToken
		result.ThreadCandidates = startable[0].ThreadCandidates
		result.ValidUntil = startable[0].ValidUntil
	default:
		result.Action = delegation.ActionAskUser
		result.Reason = "multiple_matching_candidates"
	}
	return result
}

func runDelegateStart(opts *delegateOptions) (delegateStartResult, error) {
	now := opts.now().UTC()
	token, err := delegation.DecodeCandidateToken(opts.candidateToken, now)
	if err != nil {
		return delegateStartResult{}, err
	}
	spec, err := readTaskSpec(opts.taskFile)
	if err != nil {
		return delegateStartResult{}, err
	}
	record, err := delegation.NewRequestRecord(opts.sourceSession, opts.sourceTurn, opts.parentID, opts.path, token.MachineID, spec, now)
	if err != nil {
		return delegateStartResult{}, err
	}
	record = delegation.BindRequestToCandidate(record, token)
	threadPayload, hasThread, err := resolveDelegateStartThread(opts, token, now)
	if err != nil {
		return delegateStartResult{}, err
	}
	if hasThread {
		record = delegation.BindRequestToThread(record, threadPayload)
	}
	if strings.TrimSpace(opts.storePath) == "" {
		return runDelegateStartInbox(opts, token, record, now)
	}
	path, err := delegateStorePath(opts.storePath)
	if err != nil {
		return delegateStartResult{}, err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return delegateStartResult{}, err
	}
	defer closeDB()
	var thread *delegation.RemoteThread
	if hasThread {
		existing, _, err := db.RemoteThread(opts.context(), record.RemoteThreadID)
		if err != nil {
			return delegateStartResult{}, err
		}
		value := startedRemoteThread(existing, record, threadPayload, now)
		thread = &value
	}
	record, records, idempotent, err := db.Start(opts.context(), record, thread, now)
	if err != nil {
		return delegateStartResult{}, err
	}
	state := delegation.Reduce(records, now)
	return delegateStartResult{
		DelegationID:   record.DelegationID,
		Status:         state.Status,
		MachineID:      record.MachineID,
		RemoteThreadID: record.RemoteThreadID,
		ThreadPolicy:   record.ThreadPolicy,
		Idempotent:     idempotent,
		State:          state,
		StorePath:      path,
		Transport:      "local-store",
	}, nil
}

func runDelegateStatus(opts *delegateOptions) (delegation.State, error) {
	if strings.TrimSpace(opts.storePath) == "" {
		records, err := readDelegateInboxRecordsForID(opts, opts.delegationID)
		if err != nil {
			return delegation.State{}, err
		}
		state := delegation.Reduce(records, opts.now().UTC())
		return state, syncDelegateRemoteThreadFromState(opts, state)
	}
	path, err := delegateStorePath(opts.storePath)
	if err != nil {
		return delegation.State{}, err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return delegation.State{}, err
	}
	defer closeDB()
	records, err := db.Records(opts.context(), opts.delegationID)
	if err != nil {
		return delegation.State{}, err
	}
	state := delegation.Reduce(records, opts.now().UTC())
	return state, syncDelegateRemoteThreadFromState(opts, state)
}

func readTaskSpec(path string) (delegation.TaskSpec, error) {
	raw, err := readDelegateInput(strings.TrimSpace(path))
	if err != nil {
		return delegation.TaskSpec{}, err
	}
	var spec delegation.TaskSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return delegation.TaskSpec{}, err
	}
	if err := spec.Validate(); err != nil {
		return delegation.TaskSpec{}, err
	}
	return spec, nil
}

func loadDelegateCandidates(opts *delegateOptions) ([]delegation.Candidate, error) {
	if opts.loadCandidates != nil {
		return opts.loadCandidates(opts)
	}
	if strings.TrimSpace(opts.candidateFile) == "" {
		return loadDelegateCandidatesFromTeamsRegistry(opts)
	}
	raw, err := readDelegateInput(opts.candidateFile)
	if err != nil {
		return nil, err
	}
	var direct []delegation.Candidate
	if err := json.Unmarshal(raw, &direct); err == nil {
		return direct, nil
	}
	var wrapped struct {
		Candidates []delegation.Candidate `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, err
	}
	return wrapped.Candidates, nil
}

func loadDelegateCandidatesFromTeamsRegistry(opts *delegateOptions) ([]delegation.Candidate, error) {
	session, err := openDelegateRegistry(opts)
	if err != nil {
		return nil, err
	}
	defer session.close(opts.context())
	statuses, err := session.store.Observe(opts.context(), session.cache, delegateRegistryPageLimit*delegatePageSize(opts.top), opts.now().UTC())
	if err != nil {
		return nil, err
	}
	candidates := candidatesFromMachineStatuses(statuses)
	for i := range candidates {
		candidates[i].RegistryGeneration = strings.TrimSpace(session.cache.RegistryGeneration)
	}
	return candidates, nil
}

const (
	maxDelegateInputBytes     = 1 << 20
	delegateRegistryPageLimit = 20
	maxDelegatePageSize       = 50
)

func delegatePageSize(top int) int {
	if top <= 0 {
		return maxDelegatePageSize
	}
	return min(top, maxDelegatePageSize)
}

func readDelegateInput(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxDelegateInputBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDelegateInputBytes {
		return nil, fmt.Errorf("delegation input exceeds %d bytes", maxDelegateInputBytes)
	}
	return data, nil
}

func scoreCandidate(query string, candidate *delegation.Candidate) {
	query = strings.ToLower(query)
	if candidate.Confidence > 0 {
		return
	}
	if query == "" {
		return
	}
	var score float64
	var reasons []string
	needles := append([]string{candidate.MachineID, candidate.Label, candidate.HostLabel}, candidate.Aliases...)
	for _, needle := range needles {
		needle = strings.ToLower(strings.TrimSpace(needle))
		if needle != "" && strings.Contains(query, needle) {
			score = 0.95
			reasons = append(reasons, "query matched machine alias or label")
			break
		}
	}
	if score == 0 {
		haystack := strings.ToLower(strings.Join(append(append([]string{candidate.Label, candidate.HostLabel}, candidate.Aliases...), append(candidate.Capabilities, candidate.Skills...)...), " "))
		for _, item := range append(candidate.Capabilities, candidate.Skills...) {
			item = strings.ToLower(strings.TrimSpace(item))
			if item != "" && strings.Contains(query, item) {
				score = 0.86
				reasons = append(reasons, "query matched machine capability or skill")
				break
			}
		}
		if score == 0 && strings.Contains(query, "gpu") && strings.Contains(haystack, "gpu") {
			score = 0.82
			reasons = append(reasons, "query matched GPU hint")
		}
	}
	candidate.Confidence = score
	candidate.MatchedReasons = append(candidate.MatchedReasons, reasons...)
}

func sortCandidates(candidates []delegation.Candidate) {
	for i := 0; i < len(candidates); i++ {
		for j := i + 1; j < len(candidates); j++ {
			if candidates[j].Confidence > candidates[i].Confidence ||
				(candidates[j].Confidence == candidates[i].Confidence && candidates[j].MachineID < candidates[i].MachineID) {
				candidates[i], candidates[j] = candidates[j], candidates[i]
			}
		}
	}
}

func appendMissing(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func candidatesFromMachineStatuses(statuses []machineregistry.MachineStatus) []delegation.Candidate {
	out := make([]delegation.Candidate, 0, len(statuses))
	for _, status := range statuses {
		candidate := delegation.Candidate{
			MachineID:             status.MachineID,
			InstanceID:            status.InstanceID,
			Label:                 status.MachineLabel,
			HostLabel:             status.HostLabel,
			Aliases:               append([]string(nil), status.Aliases...),
			State:                 status.State,
			Accepting:             status.Accepting && !status.Draining,
			InboxRef:              status.InboxRef,
			InboxGeneration:       status.InboxGeneration,
			CardRevision:          status.Revision,
			CapabilityFingerprint: status.CapabilityFingerprint,
			Capabilities:          append([]string(nil), status.Capabilities...),
			Skills:                append([]string(nil), status.Skills...),
			ProtocolVersions:      append([]string(nil), status.ProtocolVersions...),
			Confidence:            0,
			MatchedReasons:        nil,
		}
		if status.State != "online" {
			candidate.NotStartableReasons = append(candidate.NotStartableReasons, "machine is not online")
		}
		if !candidate.Accepting {
			candidate.NotStartableReasons = append(candidate.NotStartableReasons, "machine is not accepting delegation")
		}
		out = append(out, candidate)
	}
	return out
}

func firstDelegateValue(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
