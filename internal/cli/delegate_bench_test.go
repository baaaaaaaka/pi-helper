package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/delegation"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/machineregistry"
)

func BenchmarkDelegateOutboxSQLiteWriteAmplification(b *testing.B) {
	b.Setenv("PIH_STATE_DIR", b.TempDir())
	base := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	for _, threadCount := range []int{0, 1000, 10000} {
		b.Run(fmt.Sprintf("remote-threads-%d", threadCount), func(b *testing.B) {
			now := base
			dir := b.TempDir()
			routeStorePath := filepath.Join(dir, "routes.sqlite")
			if threadCount > 0 {
				store := delegateSQLiteFixture{}
				for i := 0; i < threadCount; i++ {
					updatedAt := base.Add(-time.Duration(i%3600) * time.Second)
					store.UpsertRemoteThread(delegation.RemoteThread{
						ThreadID:             fmt.Sprintf("rth-%05d", i),
						MachineID:            "machine-b",
						Title:                fmt.Sprintf("thread %05d", i),
						Summary:              "Prior remote work summary.",
						LastResultSummary:    "Prior useful result.",
						WorkspaceFingerprint: "workspace-1",
						SourceSessionID:      "session-a",
						State:                delegation.RemoteThreadStateIdle,
						Generation:           fmt.Sprintf("gen-%05d", i),
						CreatedAt:            base.Add(-time.Hour).Format(time.RFC3339Nano),
						UpdatedAt:            updatedAt.Format(time.RFC3339Nano),
						LastUsedAt:           updatedAt.Format(time.RFC3339Nano),
						ExpiresAt:            base.Add(time.Hour).Format(time.RFC3339Nano),
					})
				}
				if _, err := saveDelegateSQLiteFixture(routeStorePath, store); err != nil {
					b.Fatalf("seed route store: %v", err)
				}
			}
			opts := &delegateOptions{
				routeStorePath: routeStorePath,
				now:            func() time.Time { return now },
			}
			beforeIO, beforeOK := cliPerfReadProcSelfIO()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				now = base.Add(time.Duration(i) * time.Second)
				req, err := delegation.NewRequestRecord(
					"session-a",
					fmt.Sprintf("turn-%05d", i),
					"",
					[]string{"machine-a"},
					"machine-b",
					delegation.TaskSpec{Objective: "benchmark source outbox writes"},
					now,
				)
				if err != nil {
					b.Fatalf("request: %v", err)
				}
				if err := saveDelegateOutbox(opts, req, delegation.OutboxPending, "chat-inbox", "inbox-ref", "", ""); err != nil {
					b.Fatalf("pending outbox: %v", err)
				}
				if err := saveDelegateOutbox(opts, req, delegation.OutboxVisible, "chat-inbox", "inbox-ref", fmt.Sprintf("msg-%05d", i), ""); err != nil {
					b.Fatalf("visible outbox: %v", err)
				}
			}
			b.StopTimer()
			cliPerfReportProcIODelta(b, beforeIO, beforeOK, b.N)
			if info, err := os.Stat(routeStorePath); err == nil {
				b.ReportMetric(float64(info.Size()), "store_file_B")
			}
		})
	}
}

type cliPerfProcIO struct {
	writeBytes uint64
}

func cliPerfReadProcSelfIO() (cliPerfProcIO, bool) {
	raw, err := os.ReadFile("/proc/self/io")
	if err != nil {
		return cliPerfProcIO{}, false
	}
	var out cliPerfProcIO
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "write_bytes" {
			continue
		}
		parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return cliPerfProcIO{}, false
		}
		out.writeBytes = parsed
		return out, true
	}
	return cliPerfProcIO{}, false
}

func cliPerfReportProcIODelta(b *testing.B, before cliPerfProcIO, beforeOK bool, n int) {
	b.Helper()
	if !beforeOK || n <= 0 {
		return
	}
	after, afterOK := cliPerfReadProcSelfIO()
	if !afterOK || after.writeBytes < before.writeBytes {
		return
	}
	b.ReportMetric(float64(after.writeBytes-before.writeBytes)/float64(n), "disk_write_B/op")
}

func writeJSONFile(t *testing.T, name string, value any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %s: %v", name, err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func mustDelegateRequestForCLITest(t *testing.T, now time.Time) delegation.Record {
	t.Helper()
	req, err := delegation.NewRequestRecord(
		"session-a",
		"turn-1",
		"",
		[]string{"machine-a"},
		"machine-b",
		delegation.TaskSpec{Objective: "remote work"},
		now,
	)
	if err != nil {
		t.Fatalf("NewRequestRecord: %v", err)
	}
	return req
}

type fakeDelegateRegistryGraph struct {
	messagesByChat      map[string][]machineregistry.ChatMessage
	chatsByRef          map[string]string
	sendCount           int
	sendErrAfterCommit  error
	sendErrBeforeCommit error
	listErrAfterSend    error
}

func newFakeDelegateRegistryGraph() *fakeDelegateRegistryGraph {
	return &fakeDelegateRegistryGraph{
		messagesByChat: map[string][]machineregistry.ChatMessage{},
		chatsByRef:     map[string]string{},
	}
}

func (g *fakeDelegateRegistryGraph) SendHTML(_ context.Context, chatID string, content string) (machineregistry.ChatMessage, error) {
	g.sendCount++
	id := fmt.Sprintf("message-%06d", g.sendCount)
	msg := machineregistry.ChatMessage{ID: id}
	msg.Body.Content = content
	chatID = strings.TrimSpace(chatID)
	if g.sendErrBeforeCommit != nil {
		err := g.sendErrBeforeCommit
		g.sendErrBeforeCommit = nil
		return machineregistry.ChatMessage{}, err
	}
	g.messagesByChat[chatID] = append([]machineregistry.ChatMessage{msg}, g.messagesByChat[chatID]...)
	if g.sendErrAfterCommit != nil {
		err := g.sendErrAfterCommit
		g.sendErrAfterCommit = nil
		return msg, err
	}
	return msg, nil
}

func (g *fakeDelegateRegistryGraph) ListMessages(_ context.Context, chatID string, top int) ([]machineregistry.ChatMessage, error) {
	if g.listErrAfterSend != nil {
		return nil, g.listErrAfterSend
	}
	messages := g.messagesByChat[strings.TrimSpace(chatID)]
	if top <= 0 || top > len(messages) {
		top = len(messages)
	}
	return append([]machineregistry.ChatMessage(nil), messages[:top]...), nil
}

func (g *fakeDelegateRegistryGraph) CreateOrGetMeetingChatWindow(_ context.Context, topic string, externalID string, _ time.Time, _ time.Time) (machineregistry.Chat, machineregistry.OnlineMeeting, error) {
	externalID = strings.TrimSpace(externalID)
	chatID := g.chatsByRef[externalID]
	if chatID == "" {
		chatID = "chat-" + externalID
		g.chatsByRef[externalID] = chatID
	}
	return machineregistry.Chat{ID: chatID, Topic: topic, ChatType: "meeting"}, machineregistry.OnlineMeeting{ID: "meeting-" + externalID}, nil
}

func (g *fakeDelegateRegistryGraph) sendCountForChat(chatID string) int {
	return len(g.messagesByChat[strings.TrimSpace(chatID)])
}

type fakeMachineRegistryGraph struct {
	messages  []machineregistry.ChatMessage
	sendCount int
}

func newFakeMachineRegistryGraph() *fakeMachineRegistryGraph {
	return &fakeMachineRegistryGraph{}
}

func (g *fakeMachineRegistryGraph) SendHTML(_ context.Context, _ string, content string) (machineregistry.ChatMessage, error) {
	g.sendCount++
	id := fmt.Sprintf("machine-message-%06d", g.sendCount)
	msg := machineregistry.ChatMessage{ID: id}
	msg.Body.Content = content
	g.messages = append([]machineregistry.ChatMessage{msg}, g.messages...)
	return msg, nil
}

func (g *fakeMachineRegistryGraph) UpdateChatMessageHTML(context.Context, string, string, string) error {
	return fmt.Errorf("fake machine registry has no existing slot")
}

func (g *fakeMachineRegistryGraph) ListMessages(_ context.Context, _ string, top int) ([]machineregistry.ChatMessage, error) {
	if top <= 0 || top > len(g.messages) {
		top = len(g.messages)
	}
	return append([]machineregistry.ChatMessage(nil), g.messages[:top]...), nil
}

func (g *fakeMachineRegistryGraph) CreateOrGetMeetingChatWindow(_ context.Context, _ string, externalID string, _ time.Time, _ time.Time) (machineregistry.Chat, machineregistry.OnlineMeeting, error) {
	chatID := "chat-registry"
	meetingID := "meeting-registry"
	if strings.Contains(externalID, "inbox") {
		chatID = "chat-inbox"
		meetingID = "meeting-inbox"
	}
	return machineregistry.Chat{ID: chatID}, machineregistry.OnlineMeeting{ID: meetingID, ChatThreadID: chatID}, nil
}

func (g *fakeMachineRegistryGraph) GetOnlineMeeting(_ context.Context, meetingID string) (machineregistry.OnlineMeeting, error) {
	threadID := "chat-registry"
	if strings.Contains(meetingID, "inbox") {
		threadID = "chat-inbox"
	}
	return machineregistry.OnlineMeeting{ID: meetingID, ChatThreadID: threadID}, nil
}

func (g *fakeMachineRegistryGraph) UpdateOnlineMeetingWindow(context.Context, string, time.Time, time.Time) (machineregistry.OnlineMeeting, error) {
	return machineregistry.OnlineMeeting{ID: "meeting-registry", ChatThreadID: "chat-registry"}, nil
}
