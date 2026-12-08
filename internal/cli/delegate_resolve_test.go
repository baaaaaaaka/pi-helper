package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/delegation"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/machineregistry"
)

func TestDelegateResolveReturnsSingleStartCandidate(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	candidatesPath := writeJSONFile(t, "candidates.json", []delegation.Candidate{
		{MachineID: "machine-b", Label: "Windows GPU", Aliases: []string{"B", "win-gpu"}, State: "online", Accepting: true},
		{MachineID: "machine-c", Label: "Linux CPU", Aliases: []string{"C"}, State: "stale", Accepting: true},
	})
	result, err := runDelegateResolve(&delegateOptions{
		query:         "让 B 这台 Windows GPU 看一下",
		candidateFile: candidatesPath,
		now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("runDelegateResolve: %v", err)
	}
	if result.Action != delegation.ActionStart || result.CandidateToken == "" {
		t.Fatalf("resolve result = %#v, want start with token", result)
	}
	payload, err := delegation.DecodeCandidateToken(result.CandidateToken, now)
	if err != nil {
		t.Fatalf("candidate token invalid: %v", err)
	}
	if payload.MachineID != "machine-b" {
		t.Fatalf("payload = %#v, want machine-b", payload)
	}
}

func TestDelegateResolveAsksWhenMultipleMachinesMatch(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	candidatesPath := writeJSONFile(t, "candidates.json", []delegation.Candidate{
		{MachineID: "machine-b", Label: "GPU A", State: "online", Accepting: true, Confidence: 0.9},
		{MachineID: "machine-c", Label: "GPU B", State: "online", Accepting: true, Confidence: 0.9},
	})
	result, err := runDelegateResolve(&delegateOptions{
		query:         "找一台 GPU 机器",
		candidateFile: candidatesPath,
		now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("runDelegateResolve: %v", err)
	}
	if result.Action != delegation.ActionAskUser {
		t.Fatalf("resolve action = %q, want ask_user", result.Action)
	}
}

func TestDelegateResolveReturnsAllCandidatesWhenNoConfidentMatch(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	var candidates []delegation.Candidate
	for i := 0; i < 6; i++ {
		candidates = append(candidates, delegation.Candidate{
			MachineID: fmt.Sprintf("machine-%02d", i),
			Label:     fmt.Sprintf("worker-%02d", i),
			State:     "online",
			Accepting: true,
		})
	}
	candidates = append(candidates, delegation.Candidate{
		MachineID: "machine-stale",
		Label:     "stale-worker",
		State:     "stale",
		Accepting: true,
	})
	candidatesPath := writeJSONFile(t, "candidates.json", candidates)
	result, err := runDelegateResolve(&delegateOptions{
		query:         "需要另一台机器看一下这个问题",
		candidateFile: candidatesPath,
		now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("runDelegateResolve: %v", err)
	}
	if result.Action != delegation.ActionAskUser || result.Reason != "online_candidates_available_no_confident_match" {
		t.Fatalf("resolve result = %#v, want ask_user because online machines are available", result)
	}
	if len(result.Candidates) != len(candidates) {
		t.Fatalf("candidates = %d, want all %d", len(result.Candidates), len(candidates))
	}
	onlineWithTokens := 0
	staleWithReason := false
	for _, candidate := range result.Candidates {
		if candidate.State == "online" && candidate.Accepting && candidate.CandidateToken != "" {
			onlineWithTokens++
		}
		if candidate.MachineID == "machine-stale" && strings.Contains(strings.Join(candidate.NotStartableReasons, " "), "not online") {
			staleWithReason = true
		}
	}
	if onlineWithTokens != 6 {
		t.Fatalf("online candidates with tokens = %d, want 6: %#v", onlineWithTokens, result.Candidates)
	}
	if !staleWithReason {
		t.Fatalf("stale candidate missing not-startable reason: %#v", result.Candidates)
	}
}

func TestDelegateResolveDoesNotAskWhenNoMachineIsAvailable(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	candidatesPath := writeJSONFile(t, "candidates.json", []delegation.Candidate{
		{MachineID: "machine-stale", Label: "stale-worker", State: "stale", Accepting: true, Confidence: 0.95},
		{MachineID: "machine-draining", Label: "draining-worker", State: "online", Accepting: false, Confidence: 0.95},
	})
	result, err := runDelegateResolve(&delegateOptions{
		query:         "用 stale-worker 看一下",
		candidateFile: candidatesPath,
		now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("runDelegateResolve: %v", err)
	}
	if result.Action != delegation.ActionDoNotDelegate || result.Reason != "no_online_matching_candidate" {
		t.Fatalf("resolve result = %#v, want do_not_delegate when no online accepting machine is startable", result)
	}
	if len(result.Candidates) != 2 {
		t.Fatalf("candidates = %#v, want unavailable machines visible for diagnosis", result.Candidates)
	}
}

func TestDelegateResolveDefaultsToInjectedRegistryCandidateLoader(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	called := false
	result, err := runDelegateResolve(&delegateOptions{
		query: "ask B",
		now:   func() time.Time { return now },
		loadCandidates: func(opts *delegateOptions) ([]delegation.Candidate, error) {
			called = true
			if opts.query != "ask B" {
				t.Fatalf("query = %q", opts.query)
			}
			return []delegation.Candidate{{
				MachineID:       "machine-b",
				Label:           "B",
				Aliases:         []string{"B"},
				State:           "online",
				Accepting:       true,
				InboxRef:        "pih-inbox-ref-b",
				InboxGeneration: "gen-b",
				Confidence:      0.95,
			}}, nil
		},
	})
	if err != nil {
		t.Fatalf("runDelegateResolve: %v", err)
	}
	if !called {
		t.Fatal("default candidate loader was not called")
	}
	if result.Action != delegation.ActionStart || result.CandidateToken == "" {
		t.Fatalf("result = %#v, want start with token", result)
	}
	payload, err := delegation.DecodeCandidateToken(result.CandidateToken, now)
	if err != nil {
		t.Fatalf("decode token: %v", err)
	}
	if payload.InboxRef != "pih-inbox-ref-b" || payload.InboxGeneration != "gen-b" {
		t.Fatalf("payload = %#v, want inbox locator", payload)
	}
}

func TestDelegateResolveReturnsRemoteThreadReuseCandidates(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	routeStorePath := filepath.Join(t.TempDir(), "routes.sqlite")
	store := delegateSQLiteFixture{}
	store.UpsertRemoteThread(delegation.RemoteThread{
		ThreadID:             "rth-existing",
		MachineID:            "machine-b",
		Title:                "Remote log investigation",
		Summary:              "Previous turn inspected Windows logs.",
		LastResultSummary:    "Need to continue from error code 42.",
		WorkspaceFingerprint: "workspace-1",
		SourceSessionID:      "session-a",
		State:                delegation.RemoteThreadStateIdle,
		LastUsedAt:           now.Add(-time.Minute).Format(time.RFC3339Nano),
		UpdatedAt:            now.Add(-time.Minute).Format(time.RFC3339Nano),
		ExpiresAt:            now.Add(time.Hour).Format(time.RFC3339Nano),
		Generation:           "thread-gen",
	})
	if _, err := saveDelegateSQLiteFixture(routeStorePath, store); err != nil {
		t.Fatalf("SaveStore: %v", err)
	}
	candidatesPath := writeJSONFile(t, "candidates.json", []delegation.Candidate{{
		MachineID:       "machine-b",
		Label:           "Windows GPU",
		State:           "online",
		Accepting:       true,
		Confidence:      0.95,
		InboxRef:        "pih-inbox-ref-b",
		InboxGeneration: "gen-b",
	}})
	result, err := runDelegateResolve(&delegateOptions{
		query:                "让 Windows GPU 继续看之前的日志问题",
		candidateFile:        candidatesPath,
		sourceSession:        "session-a",
		workspaceFingerprint: "workspace-1",
		routeStorePath:       routeStorePath,
		now:                  func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("runDelegateResolve: %v", err)
	}
	if result.Action != delegation.ActionStart || result.NewThreadToken == "" || len(result.ThreadCandidates) != 1 {
		t.Fatalf("result = %#v, want start with new and reuse thread tokens", result)
	}
	newPayload, err := delegation.DecodeThreadToken(result.NewThreadToken, now)
	if err != nil {
		t.Fatalf("decode new thread token: %v", err)
	}
	if newPayload.Policy != delegation.ThreadPolicyNew || newPayload.InboxRef != "pih-inbox-ref-b" || newPayload.InboxGeneration != "gen-b" {
		t.Fatalf("new payload = %#v", newPayload)
	}
	reuse := result.ThreadCandidates[0]
	if reuse.ThreadID != "rth-existing" || reuse.ThreadToken == "" || reuse.ReuseConfidence <= 0.8 {
		t.Fatalf("reuse candidate = %#v", reuse)
	}
	reusePayload, err := delegation.DecodeThreadToken(reuse.ThreadToken, now)
	if err != nil {
		t.Fatalf("decode reuse token: %v", err)
	}
	if reusePayload.Policy != delegation.ThreadPolicyReuse || reusePayload.ThreadID != "rth-existing" || reusePayload.ThreadGeneration != "thread-gen" {
		t.Fatalf("reuse payload = %#v", reusePayload)
	}
}

func TestDelegateResolveFiltersUnavailableRemoteThreadCandidates(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	routeStorePath := filepath.Join(t.TempDir(), "routes.sqlite")
	store := delegateSQLiteFixture{}
	for _, thread := range []delegation.RemoteThread{
		{
			ThreadID:             "rth-idle",
			MachineID:            "machine-b",
			Title:                "idle",
			WorkspaceFingerprint: "workspace-1",
			SourceSessionID:      "session-a",
			State:                delegation.RemoteThreadStateIdle,
			LastUsedAt:           now.Add(-time.Minute).Format(time.RFC3339Nano),
			ExpiresAt:            now.Add(time.Hour).Format(time.RFC3339Nano),
			Generation:           "gen-idle",
		},
		{
			ThreadID:           "rth-active",
			MachineID:          "machine-b",
			State:              delegation.RemoteThreadStateActive,
			ActiveDelegationID: "del-active",
			LastUsedAt:         now.Add(-2 * time.Minute).Format(time.RFC3339Nano),
			ExpiresAt:          now.Add(time.Hour).Format(time.RFC3339Nano),
			Generation:         "gen-active",
		},
		{
			ThreadID:   "rth-stale",
			MachineID:  "machine-b",
			State:      delegation.RemoteThreadStateStale,
			LastUsedAt: now.Add(-3 * time.Minute).Format(time.RFC3339Nano),
			ExpiresAt:  now.Add(time.Hour).Format(time.RFC3339Nano),
			Generation: "gen-stale",
		},
		{
			ThreadID:   "rth-closed",
			MachineID:  "machine-b",
			State:      delegation.RemoteThreadStateClosed,
			LastUsedAt: now.Add(-4 * time.Minute).Format(time.RFC3339Nano),
			ExpiresAt:  now.Add(time.Hour).Format(time.RFC3339Nano),
			Generation: "gen-closed",
		},
	} {
		store.UpsertRemoteThread(thread)
	}
	if _, err := saveDelegateSQLiteFixture(routeStorePath, store); err != nil {
		t.Fatalf("SaveStore: %v", err)
	}
	candidatesPath := writeJSONFile(t, "candidates.json", []delegation.Candidate{{
		MachineID:  "machine-b",
		Label:      "B",
		State:      "online",
		Accepting:  true,
		Confidence: 0.95,
	}})
	result, err := runDelegateResolve(&delegateOptions{
		query:                "ask B",
		candidateFile:        candidatesPath,
		sourceSession:        "session-a",
		workspaceFingerprint: "workspace-1",
		routeStorePath:       routeStorePath,
		now:                  func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("runDelegateResolve: %v", err)
	}
	if len(result.ThreadCandidates) != 1 || result.ThreadCandidates[0].ThreadID != "rth-idle" {
		t.Fatalf("thread candidates = %#v, want only idle reusable thread", result.ThreadCandidates)
	}
}

func TestCandidatesFromMachineStatusesPreservesAvailabilitySignals(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	candidates := candidatesFromMachineStatuses([]machineregistry.MachineStatus{
		{
			MachineID:             "machine-a",
			InstanceID:            "instance-a",
			MachineLabel:          "A",
			HostLabel:             "host-a",
			Aliases:               []string{"gpu-a"},
			State:                 "online",
			Accepting:             true,
			InboxRef:              "inbox-a",
			InboxGeneration:       "gen-a",
			Revision:              17,
			CapabilityFingerprint: "cap-fp",
			Capabilities:          []string{"gpu"},
			Skills:                []string{"cxp"},
			ProtocolVersions:      []string{"cxp-delegation-v1"},
		},
		{MachineID: "machine-b", MachineLabel: "B", State: "online", Accepting: true, Draining: true},
		{MachineID: "machine-c", MachineLabel: "C", State: "stale", Accepting: true},
	})
	if len(candidates) != 3 {
		t.Fatalf("candidates = %#v", candidates)
	}
	if !candidates[0].Accepting || len(candidates[0].NotStartableReasons) != 0 || candidates[0].Aliases[0] != "gpu-a" {
		t.Fatalf("online accepting candidate = %#v", candidates[0])
	}
	if candidates[0].InboxRef != "inbox-a" || candidates[0].InboxGeneration != "gen-a" {
		t.Fatalf("online accepting candidate lost inbox locator: %#v", candidates[0])
	}
	if candidates[0].InstanceID != "instance-a" || candidates[0].HostLabel != "host-a" || candidates[0].CardRevision != 17 ||
		candidates[0].CapabilityFingerprint != "cap-fp" || len(candidates[0].Capabilities) != 1 || candidates[0].Capabilities[0] != "gpu" ||
		len(candidates[0].Skills) != 1 || candidates[0].Skills[0] != "cxp" ||
		len(candidates[0].ProtocolVersions) != 1 || candidates[0].ProtocolVersions[0] != "cxp-delegation-v1" {
		t.Fatalf("online accepting candidate lost metadata: %#v", candidates[0])
	}
	if candidates[1].Accepting || !strings.Contains(strings.Join(candidates[1].NotStartableReasons, " "), "not accepting") {
		t.Fatalf("draining candidate = %#v, want not accepting", candidates[1])
	}
	if candidates[2].Accepting == false || !strings.Contains(strings.Join(candidates[2].NotStartableReasons, " "), "not online") {
		t.Fatalf("stale candidate = %#v, want not online reason while preserving accepting flag", candidates[2])
	}
}

func TestDelegateResolveMatchesCapabilitiesAndBindsCandidateMetadata(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	fingerprint := machineregistry.CapabilityFingerprint([]string{"windows", "gpu"})
	candidatesPath := writeJSONFile(t, "candidates.json", []delegation.Candidate{{
		MachineID:             "machine-b",
		Label:                 "Remote workstation",
		HostLabel:             "buildbox",
		State:                 "online",
		Accepting:             true,
		InboxRef:              "pih-inbox-ref-b",
		InboxGeneration:       "gen-b",
		RegistryGeneration:    "registry-gen",
		CardRevision:          11,
		CapabilityFingerprint: fingerprint,
		Capabilities:          []string{"windows", "gpu"},
		Skills:                []string{"cxp"},
		ProtocolVersions:      []string{"cxp-delegation-v1"},
	}})
	result, err := runDelegateResolve(&delegateOptions{
		query:         "让有 gpu capability 的机器帮我看一下",
		candidateFile: candidatesPath,
		now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("runDelegateResolve: %v", err)
	}
	if result.Action != delegation.ActionStart || result.CandidateToken == "" {
		t.Fatalf("result = %#v, want capability match start", result)
	}
	if len(result.Candidates) != 1 || result.Candidates[0].Confidence < 0.8 || !strings.Contains(strings.Join(result.Candidates[0].MatchedReasons, " "), "capability") {
		t.Fatalf("candidates = %#v, want capability-scored match", result.Candidates)
	}
	payload, err := delegation.DecodeCandidateToken(result.CandidateToken, now)
	if err != nil {
		t.Fatalf("DecodeCandidateToken: %v", err)
	}
	if payload.InboxGeneration != "gen-b" || payload.RegistryGeneration != "registry-gen" || payload.CardRevision != 11 ||
		payload.CapabilityFingerprint != fingerprint || len(payload.ProtocolVersions) != 1 || payload.ProtocolVersions[0] != "cxp-delegation-v1" {
		t.Fatalf("payload = %#v, want candidate metadata binding", payload)
	}
}

func TestDelegateStartBindsNewThreadTokenAndTracksRemoteThread(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	storePath := filepath.Join(t.TempDir(), "delegation.sqlite")
	taskPath := writeJSONFile(t, "task.json", delegation.TaskSpec{
		Title:     "Remote logs",
		Objective: "Inspect the remote logs.",
	})
	candidate := delegation.Candidate{MachineID: "machine-b", InboxRef: "pih-inbox-ref-b", InboxGeneration: "gen-b"}
	candidateToken, _, err := delegation.NewCandidateTokenForCandidate(candidate, now, time.Hour)
	if err != nil {
		t.Fatalf("NewCandidateTokenForCandidate: %v", err)
	}
	threadToken, threadPayload, err := delegation.NewThreadTokenForCandidate(candidate, "session-a", "workspace-1", now, time.Hour)
	if err != nil {
		t.Fatalf("NewThreadTokenForCandidate: %v", err)
	}
	result, err := runDelegateStart(&delegateOptions{
		storePath:            storePath,
		candidateToken:       candidateToken,
		newThreadToken:       threadToken,
		taskFile:             taskPath,
		sourceSession:        "session-a",
		sourceTurn:           "turn-1",
		workspaceFingerprint: "workspace-1",
		path:                 []string{"machine-a"},
		now:                  func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("runDelegateStart: %v", err)
	}
	if result.RemoteThreadID != threadPayload.ThreadID || result.ThreadPolicy != delegation.ThreadPolicyNew {
		t.Fatalf("result = %#v, want bound new remote thread", result)
	}
	if result.State.Request == nil || result.State.Request.RemoteThreadID != threadPayload.ThreadID || result.State.Request.ThreadGeneration == "" {
		t.Fatalf("request = %#v, want thread fields", result.State.Request)
	}
	thread, ok, err := readDelegateTestThread(storePath, threadPayload.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || thread.State != delegation.RemoteThreadStateActive || thread.ActiveDelegationID != result.DelegationID ||
		thread.SourceSessionID != "session-a" || thread.WorkspaceFingerprint != "workspace-1" {
		t.Fatalf("thread = %#v ok=%v, want active tracked thread", thread, ok)
	}
}

func TestDelegateStartRejectsInvalidThreadTokens(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	taskPath := writeJSONFile(t, "task.json", delegation.TaskSpec{Objective: "remote work"})
	candidateToken, _, err := delegation.NewCandidateTokenForCandidate(delegation.Candidate{MachineID: "machine-b"}, now, time.Hour)
	if err != nil {
		t.Fatalf("NewCandidateTokenForCandidate: %v", err)
	}
	wrongMachineToken, err := delegation.EncodeThreadToken(delegation.ThreadTokenPayload{
		Policy:     delegation.ThreadPolicyNew,
		ThreadID:   "rth-wrong",
		MachineID:  "machine-c",
		ObservedAt: now.Format(time.RFC3339Nano),
		ValidUntil: now.Add(time.Hour).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("EncodeThreadToken wrong machine: %v", err)
	}
	_, err = runDelegateStart(&delegateOptions{
		storePath:      filepath.Join(t.TempDir(), "delegation.sqlite"),
		candidateToken: candidateToken,
		newThreadToken: wrongMachineToken,
		taskFile:       taskPath,
		now:            func() time.Time { return now },
	})
	if err == nil || !strings.Contains(err.Error(), "does not match candidate") {
		t.Fatalf("wrong machine err = %v, want mismatch", err)
	}

	reuseToken, err := delegation.EncodeThreadToken(delegation.ThreadTokenPayload{
		Policy:           delegation.ThreadPolicyReuse,
		ThreadID:         "rth-missing",
		MachineID:        "machine-b",
		ThreadGeneration: "gen-missing",
		ObservedAt:       now.Format(time.RFC3339Nano),
		ValidUntil:       now.Add(time.Hour).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("EncodeThreadToken reuse: %v", err)
	}
	_, err = runDelegateStart(&delegateOptions{
		storePath:      filepath.Join(t.TempDir(), "delegation.sqlite"),
		candidateToken: candidateToken,
		threadToken:    reuseToken,
		taskFile:       taskPath,
		now:            func() time.Time { return now },
	})
	if err == nil || !strings.Contains(err.Error(), "not known locally") {
		t.Fatalf("missing reuse thread err = %v, want local validation failure", err)
	}

	activeStorePath := filepath.Join(t.TempDir(), "active-routes.sqlite")
	activeStore := delegateSQLiteFixture{}
	activeStore.UpsertRemoteThread(delegation.RemoteThread{
		ThreadID:           "rth-active",
		MachineID:          "machine-b",
		State:              delegation.RemoteThreadStateActive,
		ActiveDelegationID: "del-active",
		Generation:         "gen-active",
		UpdatedAt:          now.Format(time.RFC3339Nano),
		ExpiresAt:          now.Add(time.Hour).Format(time.RFC3339Nano),
	})
	if _, err := saveDelegateSQLiteFixture(activeStorePath, activeStore); err != nil {
		t.Fatalf("SaveStore active: %v", err)
	}
	activeToken, err := delegation.EncodeThreadToken(delegation.ThreadTokenPayload{
		Policy:           delegation.ThreadPolicyReuse,
		ThreadID:         "rth-active",
		MachineID:        "machine-b",
		ThreadGeneration: "gen-active",
		ObservedAt:       now.Format(time.RFC3339Nano),
		ValidUntil:       now.Add(time.Hour).Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("EncodeThreadToken active: %v", err)
	}
	_, err = runDelegateStart(&delegateOptions{
		storePath:      filepath.Join(t.TempDir(), "delegation.sqlite"),
		routeStorePath: activeStorePath,
		candidateToken: candidateToken,
		threadToken:    activeToken,
		taskFile:       taskPath,
		now:            func() time.Time { return now },
	})
	if err == nil || !strings.Contains(err.Error(), "remote thread is active") {
		t.Fatalf("active reuse thread err = %v, want active rejection", err)
	}
}
