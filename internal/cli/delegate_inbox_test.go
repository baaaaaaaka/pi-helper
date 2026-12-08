package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/delegation"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/machineregistry"
)

func TestDelegateStartDefaultTransportRejectsTokenWithoutInboxRef(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	taskPath := writeJSONFile(t, "task.json", delegation.TaskSpec{Objective: "remote work"})
	token, _, err := delegation.NewCandidateToken("machine-b", now, time.Hour)
	if err != nil {
		t.Fatalf("NewCandidateToken: %v", err)
	}
	_, err = runDelegateStart(&delegateOptions{
		candidateToken: token,
		taskFile:       taskPath,
		now:            func() time.Time { return now },
	})
	if err == nil || !strings.Contains(err.Error(), "missing inbox_ref") {
		t.Fatalf("start err = %v, want missing inbox_ref", err)
	}
}

func TestDelegateStatusSyncsRemoteThreadFromTerminalUpdate(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	graph := newFakeDelegateRegistryGraph()
	open := func(opts *delegateOptions) (*delegateRegistrySession, error) {
		return &delegateRegistrySession{graph: graph, chatID: "chat-registry", close: func(context.Context) error { return nil }}, nil
	}
	req := mustDelegateRequestForCLITest(t, now)
	req.InboxRef = "pih-inbox-ref-b"
	req.InboxGeneration = "gen-b"
	req.RemoteThreadID = "rth-existing"
	req.ThreadPolicy = delegation.ThreadPolicyReuse
	req.ThreadGeneration = "gen-existing"
	claim, err := delegation.NewClaimRecord(req.DelegationID, "machine-b", "worker-b-1", 1, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	result, err := delegation.NewResultRecord(req.DelegationID, claim, delegation.StateComplete, "fresh result", 1, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("result: %v", err)
	}
	result.ThreadUpdate = &delegation.ThreadUpdate{
		Title:             "Updated remote thread",
		SummaryDelta:      "Looked at the new logs.",
		LastResultSummary: "fresh result",
	}
	for _, record := range []delegation.Record{req, claim, result} {
		if _, err := graph.SendHTML(context.Background(), "chat-pih-inbox-ref-b", delegation.RenderRecordHTML(record)); err != nil {
			t.Fatalf("seed %s: %v", record.Kind, err)
		}
	}
	routeStorePath := filepath.Join(t.TempDir(), "routes.sqlite")
	store := delegateSQLiteFixture{}
	store.UpsertRoute(delegation.Route{
		DelegationID:     req.DelegationID,
		SourceKey:        req.SourceKey,
		MachineID:        req.MachineID,
		InboxRef:         "pih-inbox-ref-b",
		InboxGeneration:  "gen-b",
		RemoteThreadID:   req.RemoteThreadID,
		ThreadPolicy:     req.ThreadPolicy,
		ThreadGeneration: req.ThreadGeneration,
		UpdatedAt:        now.Format(time.RFC3339Nano),
	})
	store.UpsertRemoteThread(delegation.RemoteThread{
		ThreadID:           req.RemoteThreadID,
		MachineID:          req.MachineID,
		Title:              "Old title",
		Summary:            "Old summary.",
		State:              delegation.RemoteThreadStateActive,
		ActiveDelegationID: req.DelegationID,
		Generation:         req.ThreadGeneration,
		UpdatedAt:          now.Format(time.RFC3339Nano),
		ExpiresAt:          now.Add(time.Hour).Format(time.RFC3339Nano),
	})
	if _, err := saveDelegateSQLiteFixture(routeStorePath, store); err != nil {
		t.Fatalf("save route store: %v", err)
	}
	state, err := runDelegateStatus(&delegateOptions{
		delegationID:   req.DelegationID,
		now:            func() time.Time { return now.Add(3 * time.Minute) },
		openRegistry:   open,
		routeStorePath: routeStorePath,
	})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if state.Status != delegation.StateComplete {
		t.Fatalf("state = %#v, want complete", state)
	}
	thread, ok, err := readDelegateTestThread(routeStorePath, req.RemoteThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || thread.State != delegation.RemoteThreadStateIdle || thread.ActiveDelegationID != "" ||
		thread.Title != "Updated remote thread" || !strings.Contains(thread.Summary, "Looked at the new logs.") ||
		thread.LastResultSummary != "fresh result" {
		t.Fatalf("thread = %#v ok=%v, want synced idle thread summary", thread, ok)
	}
	firstUpdatedAt := thread.UpdatedAt
	firstLastUsedAt := thread.LastUsedAt
	firstTerminalID := thread.LastTerminalRecordID
	if firstTerminalID != result.RecordID {
		t.Fatalf("last terminal id = %q, want %q", firstTerminalID, result.RecordID)
	}
	if _, err := runDelegateStatus(&delegateOptions{
		delegationID:   req.DelegationID,
		now:            func() time.Time { return now.Add(10 * time.Minute) },
		openRegistry:   open,
		routeStorePath: routeStorePath,
	}); err != nil {
		t.Fatalf("second status: %v", err)
	}
	thread, ok, err = readDelegateTestThread(routeStorePath, req.RemoteThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || thread.UpdatedAt != firstUpdatedAt || thread.LastUsedAt != firstLastUsedAt || thread.LastTerminalRecordID != firstTerminalID {
		t.Fatalf("thread after second status = %#v ok=%v, want unchanged terminal sync", thread, ok)
	}
}

func TestDelegateInboxStatusReadsPagedResult(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	graph := newFakeDelegateRegistryGraph()
	open := func(opts *delegateOptions) (*delegateRegistrySession, error) {
		return &delegateRegistrySession{graph: graph, chatID: "chat-registry", close: func(context.Context) error { return nil }}, nil
	}
	req := mustDelegateRequestForCLITest(t, now)
	req.InboxRef = "pih-inbox-ref-b"
	req.InboxGeneration = "gen-b"
	claim, err := delegation.NewClaimRecord(req.DelegationID, "machine-b", "worker-b-1", 1, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	result, err := delegation.NewResultRecord(req.DelegationID, claim, delegation.StateComplete, "paged answer", 1, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("result: %v", err)
	}
	for _, record := range []delegation.Record{req, claim, result} {
		if _, err := graph.SendHTML(context.Background(), "chat-pih-inbox-ref-b", delegation.RenderRecordHTML(record)); err != nil {
			t.Fatalf("seed %s: %v", record.Kind, err)
		}
	}
	for i := 0; i < 55; i++ {
		if _, err := graph.SendHTML(context.Background(), "chat-pih-inbox-ref-b", fmt.Sprintf("<p>noise %02d</p>", i)); err != nil {
			t.Fatalf("seed noise %d: %v", i, err)
		}
	}
	routeStorePath := filepath.Join(t.TempDir(), "routes.sqlite")
	store := delegateSQLiteFixture{}
	store.UpsertRoute(delegation.Route{
		DelegationID:    req.DelegationID,
		SourceKey:       req.SourceKey,
		MachineID:       req.MachineID,
		InboxRef:        "pih-inbox-ref-b",
		InboxGeneration: "gen-b",
		UpdatedAt:       now.Format(time.RFC3339Nano),
	})
	if _, err := saveDelegateSQLiteFixture(routeStorePath, store); err != nil {
		t.Fatalf("save route: %v", err)
	}
	state, err := runDelegateStatus(&delegateOptions{
		delegationID:   req.DelegationID,
		now:            func() time.Time { return now.Add(3 * time.Minute) },
		openRegistry:   open,
		routeStorePath: routeStorePath,
	})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if state.Status != delegation.StateComplete || state.Terminal == nil || state.Terminal.Body != "paged answer" {
		t.Fatalf("state = %#v, want complete result from second page", state)
	}
}

func TestDelegateInboxStartTreatsCommitThenTimeoutAsVisible(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	graph := newFakeDelegateRegistryGraph()
	graph.sendErrAfterCommit = errors.New("timeout after commit")
	open := func(opts *delegateOptions) (*delegateRegistrySession, error) {
		return &delegateRegistrySession{graph: graph, chatID: "chat-registry", close: func(context.Context) error { return nil }}, nil
	}
	taskPath := writeJSONFile(t, "task.json", delegation.TaskSpec{Objective: "remote work"})
	token, _, err := delegation.NewCandidateTokenForCandidate(delegation.Candidate{
		MachineID:       "machine-b",
		InboxRef:        "pih-inbox-ref-b",
		InboxGeneration: "gen-b",
	}, now, time.Hour)
	if err != nil {
		t.Fatalf("NewCandidateTokenForCandidate: %v", err)
	}
	routeStorePath := filepath.Join(t.TempDir(), "routes.sqlite")
	opts := &delegateOptions{
		candidateToken: token,
		taskFile:       taskPath,
		sourceSession:  "session-a",
		sourceTurn:     "turn-1",
		now:            func() time.Time { return now },
		openRegistry:   open,
		routeStorePath: routeStorePath,
	}
	result, err := runDelegateStart(opts)
	if err != nil {
		t.Fatalf("start with commit-then-timeout: %v", err)
	}
	if result.Status != delegation.StateOpen || result.Idempotent {
		t.Fatalf("result = %#v, want visible open non-idempotent start", result)
	}
	outbox, ok, err := readDelegateTestOutbox(routeStorePath, result.State.Request.RecordID)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || outbox.Status != delegation.OutboxVisible || outbox.Attempts != 1 {
		t.Fatalf("outbox = %#v ok=%v, want visible after one attempted send", outbox, ok)
	}
	second, err := runDelegateStart(opts)
	if err != nil {
		t.Fatalf("idempotent start after visible timeout: %v", err)
	}
	if !second.Idempotent || graph.sendCountForChat("chat-pih-inbox-ref-b") != 1 {
		t.Fatalf("second = %#v send=%d, want no duplicate send", second, graph.sendCountForChat("chat-pih-inbox-ref-b"))
	}
}

func TestDelegateInboxUnknownPOSTIsNotRetriedAfterVisibilityReadFailure(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	graph := newFakeDelegateRegistryGraph()
	graph.sendErrBeforeCommit = errors.New("transport outcome unknown")
	graph.listErrAfterSend = errors.New("visibility read unavailable")
	path := filepath.Join(t.TempDir(), "routes.sqlite")
	request := mustDelegateRequestForCLITest(t, now)
	request.InboxRef = "pih-inbox-ref-b"
	session := &delegateRegistrySession{graph: graph, chatID: "chat-pih-inbox-ref-b", close: func(context.Context) error { return nil }}
	opts := &delegateOptions{routeStorePath: path, now: func() time.Time { return now }}
	if _, err := appendDelegateInboxRecordWithOutbox(opts, session, session.chatID, request.InboxRef, request); err == nil {
		t.Fatal("unknown POST was reported as successful")
	}
	outbox, ok, err := readDelegateTestOutbox(path, request.RecordID)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || outbox.Status != delegation.OutboxUnknown || outbox.Attempts != 1 {
		t.Fatalf("unknown outbox = %#v ok=%v, want unknown with one attempt", outbox, ok)
	}
	graph.listErrAfterSend = nil
	if _, err := appendDelegateInboxRecordWithOutbox(opts, session, session.chatID, request.InboxRef, request); err == nil {
		t.Fatal("retry with an unknown POST witness was accepted")
	}
	if graph.sendCount != 1 {
		t.Fatalf("unknown POST was retried: send count=%d, want one", graph.sendCount)
	}
}

func TestDelegateStartRejectsStaleCandidateTokenGeneration(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	machineGraph := newFakeMachineRegistryGraph()
	inboxRef := machineregistry.InboxExternalID("registry-1", "machine-b")
	fingerprint := machineregistry.CapabilityFingerprint([]string{"gpu"})
	card := machineregistry.MachineCard{
		Kind:                  machineregistry.CardKind,
		RegistryKey:           "registry-1",
		MachineID:             "machine-b",
		MachineLabel:          "B",
		Capabilities:          []string{"gpu"},
		CapabilityFingerprint: fingerprint,
		Accepting:             true,
		InboxRef:              inboxRef,
		InboxGeneration:       "new-gen",
		Revision:              3,
		Sequence:              3,
		TTLSeconds:            int((15 * time.Minute).Seconds()),
		PublishedAt:           now.Format(time.RFC3339Nano),
		ExpiresAt:             now.Add(15 * time.Minute).Format(time.RFC3339Nano),
	}
	if _, err := machineGraph.SendHTML(context.Background(), "chat-registry", machineregistry.RenderCardHTML(card)); err != nil {
		t.Fatalf("seed card: %v", err)
	}
	open := func(opts *delegateOptions) (*delegateRegistrySession, error) {
		return &delegateRegistrySession{
			graph: newFakeDelegateRegistryGraph(),
			store: machineregistry.Store{
				Graph: machineGraph,
				Now:   func() time.Time { return now },
			},
			cache:  machineregistry.Cache{RegistryKey: "registry-1", RegistryChatID: "chat-registry", RegistryGeneration: "registry-gen"},
			chatID: "chat-registry",
			close:  func(context.Context) error { return nil },
		}, nil
	}
	token, _, err := delegation.NewCandidateTokenForCandidate(delegation.Candidate{
		MachineID:             "machine-b",
		InboxRef:              inboxRef,
		InboxGeneration:       "old-gen",
		RegistryGeneration:    "registry-gen",
		CardRevision:          3,
		CapabilityFingerprint: fingerprint,
	}, now, time.Hour)
	if err != nil {
		t.Fatalf("NewCandidateTokenForCandidate: %v", err)
	}
	taskPath := writeJSONFile(t, "task.json", delegation.TaskSpec{Objective: "remote work"})
	_, err = runDelegateStart(&delegateOptions{
		candidateToken: token,
		taskFile:       taskPath,
		sourceSession:  "session-a",
		sourceTurn:     "turn-1",
		now:            func() time.Time { return now },
		openRegistry:   open,
		routeStorePath: filepath.Join(t.TempDir(), "routes.sqlite"),
	})
	if err == nil || !strings.Contains(err.Error(), "inbox generation changed") {
		t.Fatalf("start err = %v, want stale generation rejection", err)
	}
}

func TestDelegateCommandPrintsJSON(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	candidatesPath := writeJSONFile(t, "candidates.json", []delegation.Candidate{
		{MachineID: "machine-b", Label: "B", State: "online", Accepting: true, Confidence: 0.95},
	})
	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"delegate", "resolve", "--query", "ask B", "--candidate-file", candidatesPath, "--json"})
	delegateCmd, _, err := cmd.Find([]string{"delegate"})
	if err != nil {
		t.Fatalf("find delegate: %v", err)
	}
	if delegateCmd == nil {
		t.Fatal("delegate command missing")
	}
	// Direct execution uses real time; token validity is still parseable.
	_ = now
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out.String())
	}
	var result delegation.ResolveResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out.String())
	}
	if result.Action != delegation.ActionStart || result.CandidateToken == "" {
		t.Fatalf("output = %#v", result)
	}
}

func TestDelegateCommandResolvePrintsAllVisibleCandidates(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	var candidates []delegation.Candidate
	for i := 0; i < 7; i++ {
		candidates = append(candidates, delegation.Candidate{
			MachineID: fmt.Sprintf("machine-%02d", i),
			Label:     fmt.Sprintf("worker-%02d", i),
			State:     "online",
			Accepting: true,
		})
	}
	candidatesPath := writeJSONFile(t, "candidates.json", candidates)
	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"delegate", "resolve", "--query", "找一台可用机器", "--candidate-file", candidatesPath, "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, out.String())
	}
	var result delegation.ResolveResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out.String())
	}
	if result.Action != delegation.ActionAskUser || result.Reason != "online_candidates_available_no_confident_match" {
		t.Fatalf("output = %#v, want ask_user with online candidates", result)
	}
	if len(result.Candidates) != len(candidates) {
		t.Fatalf("printed candidates = %d, want %d: %#v", len(result.Candidates), len(candidates), result.Candidates)
	}
	for i, candidate := range result.Candidates {
		if candidate.MachineID != fmt.Sprintf("machine-%02d", i) || candidate.CandidateToken == "" {
			t.Fatalf("candidate[%d] = %#v, want original order with token", i, candidate)
		}
	}
}

func TestDelegateStartRejectsLoopingPath(t *testing.T) {
	t.Setenv("PIH_STATE_DIR", t.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	taskPath := writeJSONFile(t, "task.json", delegation.TaskSpec{Objective: "remote work"})
	token, _, err := delegation.NewCandidateToken("machine-b", now, time.Hour)
	if err != nil {
		t.Fatalf("NewCandidateToken: %v", err)
	}
	_, err = runDelegateStart(&delegateOptions{
		storePath:      filepath.Join(t.TempDir(), "delegation.sqlite"),
		candidateToken: token,
		taskFile:       taskPath,
		path:           []string{"machine-a", "machine-b"},
		now:            func() time.Time { return now },
	})
	if err == nil || !strings.Contains(err.Error(), "loop") {
		t.Fatalf("start err = %v, want loop rejection", err)
	}
}

func BenchmarkDelegateResolveWithManyRemoteThreads(b *testing.B) {
	b.Setenv("PIH_STATE_DIR", b.TempDir())
	now := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	dir := b.TempDir()
	routeStorePath := filepath.Join(dir, "routes.sqlite")
	store := delegateSQLiteFixture{}
	for i := 0; i < 1000; i++ {
		store.UpsertRemoteThread(delegation.RemoteThread{
			ThreadID:             fmt.Sprintf("rth-%04d", i),
			MachineID:            "machine-b",
			Title:                fmt.Sprintf("thread %04d", i),
			Summary:              "Prior remote work summary.",
			LastResultSummary:    "Last useful result.",
			WorkspaceFingerprint: "workspace-1",
			SourceSessionID:      "session-a",
			State:                delegation.RemoteThreadStateIdle,
			LastUsedAt:           now.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339Nano),
			ExpiresAt:            now.Add(time.Hour).Format(time.RFC3339Nano),
			Generation:           fmt.Sprintf("gen-%04d", i),
		})
	}
	if _, err := saveDelegateSQLiteFixture(routeStorePath, store); err != nil {
		b.Fatalf("SaveStore: %v", err)
	}
	candidatesPath := filepath.Join(dir, "candidates.json")
	raw, err := json.Marshal([]delegation.Candidate{{
		MachineID:  "machine-b",
		Label:      "B",
		State:      "online",
		Accepting:  true,
		Confidence: 0.95,
	}})
	if err != nil {
		b.Fatalf("marshal candidates: %v", err)
	}
	if err := os.WriteFile(candidatesPath, raw, 0o600); err != nil {
		b.Fatalf("write candidates: %v", err)
	}
	opts := &delegateOptions{
		query:                "ask B to continue",
		candidateFile:        candidatesPath,
		sourceSession:        "session-a",
		workspaceFingerprint: "workspace-1",
		routeStorePath:       routeStorePath,
		now:                  func() time.Time { return now },
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		result, err := runDelegateResolve(opts)
		if err != nil {
			b.Fatalf("runDelegateResolve: %v", err)
		}
		if len(result.ThreadCandidates) != 3 {
			b.Fatalf("thread candidates = %d, want 3", len(result.ThreadCandidates))
		}
	}
}
