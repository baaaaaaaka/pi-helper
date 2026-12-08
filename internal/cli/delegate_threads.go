package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/delegation"
)

func loadDelegateRemoteThread(opts *delegateOptions, id string) (delegation.RemoteThread, bool, error) {
	path, err := delegateRouteStorePath(opts)
	if err != nil {
		return delegation.RemoteThread{}, false, err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return delegation.RemoteThread{}, false, err
	}
	defer closeDB()
	return db.RemoteThread(opts.context(), id)
}

func resolveDelegateStartThread(opts *delegateOptions, candidate delegation.CandidateTokenPayload, now time.Time) (delegation.ThreadTokenPayload, bool, error) {
	if strings.TrimSpace(opts.threadToken) != "" && strings.TrimSpace(opts.newThreadToken) != "" {
		return delegation.ThreadTokenPayload{}, false, fmt.Errorf("use either --thread-token or --new-thread-token, not both")
	}
	raw := strings.TrimSpace(firstDelegateValue(opts.threadToken, opts.newThreadToken))
	if raw == "" {
		return delegation.ThreadTokenPayload{}, false, nil
	}
	payload, err := delegation.DecodeThreadToken(raw, now)
	if err != nil {
		return delegation.ThreadTokenPayload{}, false, err
	}
	if err := matchDelegateThreadToken(opts, candidate, payload); err != nil {
		return delegation.ThreadTokenPayload{}, false, err
	}
	if payload.Policy == delegation.ThreadPolicyReuse {
		if err := validateDelegateThreadReuse(opts, payload, now); err != nil {
			return delegation.ThreadTokenPayload{}, false, err
		}
	}
	return payload, true, nil
}

func matchDelegateThreadToken(opts *delegateOptions, candidate delegation.CandidateTokenPayload, payload delegation.ThreadTokenPayload) error {
	if strings.TrimSpace(payload.MachineID) != strings.TrimSpace(candidate.MachineID) {
		return fmt.Errorf("thread token machine %s does not match candidate machine %s", payload.MachineID, candidate.MachineID)
	}
	if strings.TrimSpace(payload.InboxGeneration) != "" && strings.TrimSpace(candidate.InboxGeneration) != "" && strings.TrimSpace(payload.InboxGeneration) != strings.TrimSpace(candidate.InboxGeneration) {
		return fmt.Errorf("thread token inbox generation changed from %q to %q; run delegate resolve again", payload.InboxGeneration, candidate.InboxGeneration)
	}
	if strings.TrimSpace(opts.workspaceFingerprint) != "" && strings.TrimSpace(payload.WorkspaceFingerprint) != "" && strings.TrimSpace(opts.workspaceFingerprint) != strings.TrimSpace(payload.WorkspaceFingerprint) {
		return fmt.Errorf("thread token workspace %q does not match requested workspace %q", payload.WorkspaceFingerprint, opts.workspaceFingerprint)
	}
	return nil
}

func validateDelegateThreadReuse(opts *delegateOptions, payload delegation.ThreadTokenPayload, now time.Time) error {
	thread, ok, err := loadDelegateRemoteThread(opts, payload.ThreadID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("remote thread %s is not known locally; run delegate resolve again or start a new thread", payload.ThreadID)
	}
	if err := validateReusableThread(thread, payload.MachineID, opts, now); err != nil {
		return err
	}
	if strings.TrimSpace(payload.ThreadGeneration) != "" && strings.TrimSpace(thread.Generation) != strings.TrimSpace(payload.ThreadGeneration) {
		return fmt.Errorf("remote thread %s generation changed; run delegate resolve again", payload.ThreadID)
	}
	return nil
}

func startedRemoteThread(existing delegation.RemoteThread, record delegation.Record, payload delegation.ThreadTokenPayload, now time.Time) delegation.RemoteThread {
	thread := existing
	thread.ThreadID = strings.TrimSpace(record.RemoteThreadID)
	thread.MachineID = strings.TrimSpace(record.MachineID)
	thread.SourceSessionID = strings.TrimSpace(firstDelegateValue(record.SourceSessionID, payload.SourceSessionID, existing.SourceSessionID))
	thread.WorkspaceFingerprint = strings.TrimSpace(firstDelegateValue(payload.WorkspaceFingerprint, existing.WorkspaceFingerprint))
	thread.State = delegation.RemoteThreadStateActive
	thread.ActiveDelegationID = strings.TrimSpace(record.DelegationID)
	thread.Generation = strings.TrimSpace(firstDelegateValue(payload.ThreadGeneration, existing.Generation, delegation.NewThreadGeneration(record.RemoteThreadID, now)))
	thread.Title = firstDelegateValue(existing.Title, record.Spec.Title, record.Spec.Objective)
	thread.LastTerminalRecordID = ""
	thread.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	thread.LastUsedAt = thread.UpdatedAt
	if strings.TrimSpace(thread.CreatedAt) == "" {
		thread.CreatedAt = thread.UpdatedAt
	}
	if strings.TrimSpace(thread.ExpiresAt) == "" {
		thread.ExpiresAt = now.Add(delegation.DefaultStoreRetention).UTC().Format(time.RFC3339Nano)
	}
	return thread
}

func saveDelegateStartedRemoteThread(opts *delegateOptions, record delegation.Record, now time.Time) error {
	path, err := delegateRouteStorePath(opts)
	if err != nil {
		return err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return err
	}
	defer closeDB()
	return db.ChangeThread(opts.context(), record.RemoteThreadID, func(current *delegation.RemoteThread) error {
		if current.State == delegation.RemoteThreadStateActive && current.ActiveDelegationID != "" && current.ActiveDelegationID != record.DelegationID {
			return nil
		}
		*current = startedRemoteThread(*current, record, delegation.ThreadTokenPayload{Policy: record.ThreadPolicy, ThreadID: record.RemoteThreadID, MachineID: record.MachineID, ThreadGeneration: record.ThreadGeneration}, now)
		return nil
	})
}

func syncDelegateRemoteThreadFromState(opts *delegateOptions, state delegation.State) error {
	if state.Request == nil || strings.TrimSpace(state.Request.RemoteThreadID) == "" || !isTerminalDelegationState(state.Status) {
		return nil
	}
	path, err := delegateRouteStorePath(opts)
	if err != nil {
		return err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return err
	}
	defer closeDB()
	return db.ChangeThread(opts.context(), state.Request.RemoteThreadID, func(current *delegation.RemoteThread) error {
		if needsDelegateTerminalUpdate(*current, state) {
			updateDelegateTerminalThread(current, state, opts.now().UTC())
		}
		return nil
	})
}

func needsDelegateTerminalUpdate(thread delegation.RemoteThread, state delegation.State) bool {
	if thread.ActiveDelegationID != "" && thread.ActiveDelegationID != state.Request.DelegationID {
		return false
	}
	if thread.Generation != "" && state.Request.ThreadGeneration != "" && thread.Generation != state.Request.ThreadGeneration {
		return false
	}
	return state.Terminal == nil || state.Terminal.RecordID == "" ||
		thread.LastTerminalRecordID != state.Terminal.RecordID ||
		thread.State != delegation.RemoteThreadStateIdle || thread.ActiveDelegationID != ""
}

func updateDelegateTerminalThread(thread *delegation.RemoteThread, state delegation.State, now time.Time) {
	request := state.Request
	thread.MachineID = strings.TrimSpace(request.MachineID)
	thread.SourceSessionID = strings.TrimSpace(firstDelegateValue(thread.SourceSessionID, request.SourceSessionID))
	thread.State = delegation.RemoteThreadStateIdle
	thread.ActiveDelegationID = ""
	thread.Generation = strings.TrimSpace(firstDelegateValue(thread.Generation, request.ThreadGeneration, delegation.NewThreadGeneration(thread.ThreadID, now)))
	thread.Title = firstDelegateValue(thread.Title, request.Spec.Title, request.Spec.Objective)
	thread.UpdatedAt = now.Format(time.RFC3339Nano)
	thread.LastUsedAt = thread.UpdatedAt
	if strings.TrimSpace(thread.CreatedAt) == "" {
		thread.CreatedAt = request.CreatedAt
	}
	if state.Terminal != nil {
		applyThreadUpdateFromTerminal(thread, *state.Terminal)
		thread.LastTerminalRecordID = strings.TrimSpace(state.Terminal.RecordID)
	}
	if strings.TrimSpace(thread.ExpiresAt) == "" {
		thread.ExpiresAt = now.Add(delegation.DefaultStoreRetention).UTC().Format(time.RFC3339Nano)
	}
	thread.SummaryHash = delegation.ThreadSummaryHash(thread.Title, thread.Summary, thread.LastResultSummary)
}

func applyThreadUpdateFromTerminal(thread *delegation.RemoteThread, terminal delegation.Record) {
	if thread == nil {
		return
	}
	if terminal.Status == delegation.StateReuseRejected {
		thread.LastResultSummary = truncateForDelegateThread(terminal.Body)
		return
	}
	if terminal.ThreadUpdate != nil {
		if strings.TrimSpace(terminal.ThreadUpdate.Title) != "" {
			thread.Title = terminal.ThreadUpdate.Title
		}
		if strings.TrimSpace(terminal.ThreadUpdate.Summary) != "" {
			thread.Summary = terminal.ThreadUpdate.Summary
		} else if strings.TrimSpace(terminal.ThreadUpdate.SummaryDelta) != "" {
			thread.Summary = firstDelegateValue(thread.Summary, terminal.ThreadUpdate.SummaryDelta)
			if !strings.Contains(thread.Summary, terminal.ThreadUpdate.SummaryDelta) {
				thread.Summary = strings.TrimSpace(thread.Summary + "\n" + terminal.ThreadUpdate.SummaryDelta)
			}
		}
		if strings.TrimSpace(terminal.ThreadUpdate.LastResultSummary) != "" {
			thread.LastResultSummary = terminal.ThreadUpdate.LastResultSummary
		}
	}
	if strings.TrimSpace(thread.LastResultSummary) == "" {
		thread.LastResultSummary = truncateForDelegateThread(terminal.Body)
	}
}

func reusableThreadCandidates(threads []delegation.RemoteThread, candidate delegation.Candidate, opts *delegateOptions, now time.Time, limit int) []delegation.RemoteThreadCandidate {
	if limit <= 0 {
		limit = 3
	}
	out := make([]delegation.RemoteThreadCandidate, 0, limit)
	for _, thread := range threads {
		if err := validateReusableThread(thread, candidate.MachineID, opts, now); err != nil {
			continue
		}
		score, reasons := scoreReusableThread(thread, opts, now)
		token, payload, err := delegation.NewThreadTokenForThread(thread, now, delegation.DefaultThreadTokenTTL)
		if err != nil {
			continue
		}
		out = append(out, delegation.RemoteThreadCandidate{
			ThreadID:             thread.ThreadID,
			MachineID:            thread.MachineID,
			Title:                thread.Title,
			Summary:              thread.Summary,
			LastResultSummary:    thread.LastResultSummary,
			WorkspaceFingerprint: thread.WorkspaceFingerprint,
			SourceSessionID:      thread.SourceSessionID,
			State:                thread.State,
			LastUsedAt:           thread.LastUsedAt,
			ReuseConfidence:      score,
			ReuseReasons:         reasons,
			ThreadToken:          token,
			ValidUntil:           payload.ValidUntil,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func validateReusableThread(thread delegation.RemoteThread, machineID string, opts *delegateOptions, now time.Time) error {
	if strings.TrimSpace(thread.ThreadID) == "" {
		return fmt.Errorf("remote thread id is empty")
	}
	if strings.TrimSpace(thread.MachineID) != strings.TrimSpace(machineID) {
		return fmt.Errorf("remote thread machine mismatch")
	}
	if thread.State == delegation.RemoteThreadStateClosed || thread.State == delegation.RemoteThreadStateStale {
		return fmt.Errorf("remote thread is %s", thread.State)
	}
	if thread.State == delegation.RemoteThreadStateActive || strings.TrimSpace(thread.ActiveDelegationID) != "" {
		return fmt.Errorf("remote thread is active")
	}
	if strings.TrimSpace(opts.sourceSession) != "" && strings.TrimSpace(thread.SourceSessionID) != "" && strings.TrimSpace(opts.sourceSession) != strings.TrimSpace(thread.SourceSessionID) {
		return fmt.Errorf("remote thread source session mismatch")
	}
	if strings.TrimSpace(opts.workspaceFingerprint) != "" && strings.TrimSpace(thread.WorkspaceFingerprint) != "" && strings.TrimSpace(opts.workspaceFingerprint) != strings.TrimSpace(thread.WorkspaceFingerprint) {
		return fmt.Errorf("remote thread workspace mismatch")
	}
	expiresAt := parseDelegateTime(thread.ExpiresAt)
	if !expiresAt.IsZero() && now.After(expiresAt) {
		return fmt.Errorf("remote thread expired")
	}
	return nil
}

func scoreReusableThread(thread delegation.RemoteThread, opts *delegateOptions, now time.Time) (float64, []string) {
	score := 0.45
	var reasons []string
	if strings.TrimSpace(opts.sourceSession) != "" && strings.TrimSpace(thread.SourceSessionID) == strings.TrimSpace(opts.sourceSession) {
		score += 0.25
		reasons = append(reasons, "same source session")
	}
	if strings.TrimSpace(opts.workspaceFingerprint) != "" && strings.TrimSpace(thread.WorkspaceFingerprint) == strings.TrimSpace(opts.workspaceFingerprint) {
		score += 0.2
		reasons = append(reasons, "same workspace")
	}
	lastUsed := parseDelegateTime(firstDelegateValue(thread.LastUsedAt, thread.UpdatedAt, thread.CreatedAt))
	if !lastUsed.IsZero() && now.Sub(lastUsed) <= 2*time.Hour {
		score += 0.1
		reasons = append(reasons, "recent remote thread")
	}
	if score > 0.99 {
		score = 0.99
	}
	return score, reasons
}

func parseDelegateTime(value string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	return t
}

func truncateForDelegateThread(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= delegation.MaxRemoteThreadSummaryRunes {
		return value
	}
	return string(runes[:delegation.MaxRemoteThreadSummaryRunes])
}

func isTerminalDelegationState(status string) bool {
	switch status {
	case delegation.StateComplete, delegation.StateBlocked, delegation.StateCanceled, delegation.StateExpired, delegation.StateConflict, delegation.StateReuseRejected:
		return true
	default:
		return false
	}
}
