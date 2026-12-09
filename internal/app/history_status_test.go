package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestHistoryStatusSocketOnlyUsesReadHandler(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix daemon socket")
	}
	root, err := os.MkdirTemp("", "phr-")
	testOK(t, err)
	t.Cleanup(func() { testOK(t, os.RemoveAll(root)) })
	want := []HistoryActivity{{Session: historyTestID(root, "one"), State: HistoryRunningTeams}}
	b, err := listenAttach(root, func(context.Context, string) (endpointLease, error) {
		t.Error("status request tried to attach")
		return nil, errors.New("unexpected attachment")
	}, &diagnostics{out: io.Discard, now: time.Now})
	testOK(t, err)
	b.history = func(context.Context) []HistoryActivity { return want }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	// listenAttach has already bound the socket and published its token.
	go func() { done <- b.run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		testOK(t, b.close())
	})
	got, err := readLocalHistoryActivity(ctx, root)
	testOK(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("history activity = %+v, want %+v", got, want)
	}
}

func TestHistoryActivityUsesRunOriginAndQuestion(t *testing.T) {
	for _, test := range []struct {
		status piagent.HostStatus
		want   HistoryActivityState
	}{
		{piagent.HostStatus{Running: true, RunSource: "teams"}, HistoryRunningTeams},
		{piagent.HostStatus{Running: true, RunSource: "tui"}, HistoryRunningLocal},
		{piagent.HostStatus{Shell: true}, HistoryRunningLocal},
		{piagent.HostStatus{Running: true, RunSource: "teams", Question: true}, HistoryWaiting},
		{piagent.HostStatus{Attached: true, PendingInput: true}, HistoryIdle},
	} {
		if got := historyActivityState(test.status); got != test.want {
			t.Errorf("activity %+v = %q, want %q", test.status, got, test.want)
		}
	}
}

func TestHistoryBindingSnapshotTracksBoundChatAndAtomicReplacement(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "core.sqlite"))
	testOK(t, err)
	t.Cleanup(func() { testOK(t, st.Close()) })
	_, err = st.Acquire(store.Ident{Host: "fixture", PID: 1})
	testOK(t, err)
	first, second := historyTestID(root, "one"), historyTestID(root, "two")
	chat := addHistoryBinding(t, st, first, "chat-one")
	addHistoryBinding(t, st, second, "")
	path := filepath.Join(root, historyBindingsName)
	var reader historyBindingsReader
	var publisher historyBindingsPublisher
	publish := func() {
		testOK(t, publisher.publish(t.Context(), st, 1, time.Unix(10, 0), func(s historyBindingsSnapshot) error {
			return writeHistoryBindings(path, s)
		}))
	}
	publish()
	checkHistoryBindings(t, &reader, path, []session.SessionID{first})
	info := reader.info
	publish()
	checkHistoryBindings(t, &reader, path, []session.SessionID{first})
	if !os.SameFile(info, reader.info) {
		t.Fatal("unchanged bindings replaced the snapshot")
	}
	testOK(t, st.Update(func(tx *store.Tx) error {
		return tx.Bind(store.Thread{ConvID: chat, ThreadID: piagent.ThreadID(second), Cwd: root})
	}))
	old, err := openSnapshot(path)
	testOK(t, err)
	t.Cleanup(func() { testOK(t, old.Close()) })
	publisher.dirty = true
	publish()
	checkHistoryBindings(t, &reader, path, []session.SessionID{second})
	oldBody, err := io.ReadAll(old)
	testOK(t, err)
	if !strings.Contains(string(oldBody), piagent.ThreadID(first)) {
		t.Fatalf("open reader lost the original snapshot: %s", oldBody)
	}
	testOK(t, os.Remove(path))
	checkHistoryBindings(t, &reader, path, nil)
}

func checkHistoryBindings(t *testing.T, reader *historyBindingsReader, path string, want []session.SessionID) {
	t.Helper()
	got, err := reader.read(path)
	testOK(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings = %v, want %v", got, want)
	}
}

func addHistoryBinding(t *testing.T, st *store.Store, id session.SessionID, chat string) (conv int64) {
	t.Helper()
	testOK(t, st.Update(func(tx *store.Tx) error {
		var err error
		conv, err = tx.CreateConversation(store.NewConversation{Label: id.Path, Kind: store.KindWork, Channel: "teams", ExtChatID: chat})
		if err != nil {
			return err
		}
		return tx.Bind(store.Thread{ConvID: conv, ThreadID: piagent.ThreadID(id), Cwd: filepath.Dir(id.Path)})
	}))
	return conv
}

func historyTestID(root, name string) session.SessionID {
	return session.SessionID{Path: filepath.Join(root, name+".jsonl"), HeaderID: "daily"}
}

func TestHistoryStatusReadsSelectedProfileWithoutCreatingState(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "auth.sqlite")
	t.Setenv("PIH_TEAMS_AUTH_CONFIG", config)
	t.Setenv("PIH_TEAMS_AUTH_PROFILE", "q4")
	t.Setenv("PIH_TEAMS_FULL_TENANT_ID", "")
	t.Setenv("PIH_TEAMS_TENANT_ID", "")
	stateDir, runtimeDir := filepath.Join(root, "state"), filepath.Join(root, "run")
	status, err := NewHistoryStatusReader(runtimeDir, stateDir).Read(t.Context())
	testOK(t, err)
	entries, err := os.ReadDir(root)
	testOK(t, err)
	if len(entries) != 0 || len(status.Local) != 0 || len(status.Teams) != 0 {
		t.Fatalf("unconfigured query returned %+v and directory contents %v", status, entries)
	}

	testOK(t, chteams.UpdateAuthConfig(config, map[string]string{"tenant_id": "tenant"}))
	cfg := teamsScope(stateDir, "tenant", "q4")
	testOK(t, os.MkdirAll(filepath.Dir(cfg.Anchor), 0700))
	id := historyTestID(root, "bound")
	testOK(t, writeHistoryBindings(cfg.historyBindingsPath(), historyBindingsSnapshot{
		Generation: 1, WrittenAt: time.Unix(10, 0), Threads: []string{"legacy", piagent.ThreadID(id)},
	}))
	status, err = NewHistoryStatusReader(runtimeDir, stateDir).Read(t.Context())
	if err == nil || !reflect.DeepEqual(status.Teams, []session.SessionID{id}) || len(status.Local) != 0 {
		t.Fatalf("configured query returned %+v, %v", status, err)
	}
}

func BenchmarkHistoryBindings(b *testing.B) {
	const workChats = 10000
	root := b.TempDir()
	path := filepath.Join(root, historyBindingsName)
	idRoot := filepath.Join(filepath.VolumeName(root)+string(filepath.Separator), "work")
	threads := make([]string, workChats)
	for i := range threads {
		threads[i] = piagent.ThreadID(historyTestID(idRoot, fmt.Sprintf("sessions/project/session-%05d", i)))
	}
	testOK(b, writeHistoryBindings(path, historyBindingsSnapshot{Generation: 1, WrittenAt: time.Unix(10, 0), Threads: threads}))
	b.Run("decode", func(b *testing.B) {
		for b.Loop() {
			ids, err := loadHistoryBindings(path)
			testOK(b, err)
			if len(ids) != workChats {
				b.Fatal(len(ids))
			}
		}
	})
	b.Run("unchanged", func(b *testing.B) {
		var reader historyBindingsReader
		_, err := reader.read(path)
		testOK(b, err)
		for b.Loop() {
			_, err := reader.read(path)
			testOK(b, err)
		}
	})
}

func TestHistoryStatusDiscoversTeamsConfiguredAfterFirstRead(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "auth.sqlite")
	t.Setenv("PIH_TEAMS_AUTH_CONFIG", path)
	t.Setenv("PIH_TEAMS_AUTH_PROFILE", "late-setup")
	t.Setenv("PIH_TEAMS_FULL_TENANT_ID", "")
	t.Setenv("PIH_TEAMS_TENANT_ID", "")
	r := NewHistoryStatusReader(filepath.Join(root, "run"), root)
	got, err := r.readTeams()
	testOK(t, err)
	if len(got) != 0 {
		t.Fatalf("unconfigured Teams bindings: %v", got)
	}
	const tenant = "tenant-late-setup"
	testOK(t, chteams.UpdateAuthConfig(path, map[string]string{"tenant_id": tenant}))
	cfg := teamsScope(root, tenant, "late-setup")
	snapshot := cfg.historyBindingsPath()
	testOK(t, os.MkdirAll(filepath.Dir(snapshot), 0700))
	id := historyTestID(root, "later")
	st, err := store.Open(filepath.Join(root, "core.sqlite"))
	testOK(t, err)
	t.Cleanup(func() { testOK(t, st.Close()) })
	_, err = st.Acquire(store.Ident{Host: "fixture", PID: 1})
	testOK(t, err)
	addHistoryBinding(t, st, id, "chat")
	var publisher historyBindingsPublisher
	testOK(t, publisher.publish(t.Context(), st, 1, time.Unix(10, 0), func(s historyBindingsSnapshot) error {
		return writeHistoryBindings(snapshot, s)
	}))
	got, err = r.readTeams()
	testOK(t, err)
	if !reflect.DeepEqual(got, []session.SessionID{id}) {
		t.Fatalf("binding after setup = %v", got)
	}
}
