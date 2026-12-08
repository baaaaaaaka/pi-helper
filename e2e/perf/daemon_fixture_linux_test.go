package perf

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const (
	perfControl  = "perf-control"
	indexChats   = 10_000
	indexFiles   = 100_000
	bigFiles     = 20
	bigGrowing   = 5
	bigBytes     = 500_000_000
	sourceBatch  = 256
	proofWindow  = 8 << 10
	piProofBytes = 256
	maxHeader    = 4096
	bigEntrySize = 4096
)

type daemonFixture struct{ anchor, big string }

type indexBinding struct {
	ChatID, SessionID, SessionPath string
}

type daemonSeed struct {
	src   store.TranscriptSource
	proof store.MirrorCheckpoint
	chat  string
}

func prepareDaemonFixture(t *testing.T, env *harness.Env, graph *fakegraph.Server, model *fakemodel.Server, bench, load string) daemonFixture {
	t.Helper()
	configureDaemonPi(t, env, model, load)
	index := generate(t, bench, "L-INDEX")
	installSessions(t, index, env)
	f := daemonFixture{anchor: daemonAnchor(env)}
	bindings := indexBindings(t, index)
	if load == "append" {
		f.big = generate(t, bench, "L-BIG")
		installSessions(t, f.big, env)
	}
	seedDaemonStore(t, env, graph, f.anchor, bindings, f.big)
	return f
}

func verifyAppendProgress(t *testing.T, anchor string) {
	t.Helper()
	st, err := store.OpenWith(anchor, store.Options{ReadOnly: true})
	check(t, err)
	defer func() { check(t, st.Close()) }()
	sources, err := st.Sources()
	check(t, err)
	advanced := 0
	for _, src := range sources {
		if filepath.Base(filepath.Dir(src.Path)) == "--bench-big--" && src.Offset > bigBytes {
			advanced++
		}
	}
	if advanced != bigGrowing {
		t.Errorf("daemon advanced %d/%d L-BIG sources", advanced, bigGrowing)
	}
}

func daemonAnchor(env *harness.Env) string {
	sum := sha256.Sum256([]byte(strings.ToLower(fakegraph.TenantID) + "\x00default"))
	return filepath.Join(env.Vars["PIH_STATE_DIR"], "teams", fmt.Sprintf("%x", sum), "core.sqlite")
}

func installSessions(t *testing.T, fixture string, env *harness.Env) {
	t.Helper()
	source := filepath.Join(fixture, "sessions")
	dirs, err := os.ReadDir(source)
	check(t, err)
	for _, dir := range dirs {
		check(t, os.Rename(filepath.Join(source, dir.Name()), filepath.Join(env.SessionsDir, dir.Name())))
	}
	check(t, os.Remove(source))
	check(t, os.Symlink(env.SessionsDir, source))
}

func indexBindings(t *testing.T, index string) map[string]indexBinding {
	t.Helper()
	f, err := os.Open(filepath.Join(index, "work-chats.jsonl"))
	check(t, err)
	defer func() { check(t, f.Close()) }()
	d := json.NewDecoder(f)
	binds := make(map[string]indexBinding, indexChats)
	for range indexChats {
		var b indexBinding
		check(t, d.Decode(&b))
		rel, ok := strings.CutPrefix(b.SessionPath, "sessions/")
		if !ok || b.ChatID == "" || b.SessionID == "" || binds[rel].ChatID != "" {
			t.Fatalf("invalid index binding %v", b)
		}
		binds[rel] = b
	}
	if d.More() {
		t.Fatal("extra L-INDEX bindings")
	}
	return binds
}

func seedDaemonStore(t *testing.T, env *harness.Env, graph *fakegraph.Server, anchor string, bindings map[string]indexBinding, big string) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(anchor), 0700))
	st, err := store.Open(anchor)
	check(t, err)
	defer func() { check(t, st.Close()) }()
	_, err = st.Acquire(store.Ident{Host: "fixture", PID: os.Getpid(), BootID: "fixture"})
	check(t, err)
	defer func() { check(t, st.Release()) }()
	control := createChat(t, graph, st, perfControl, "control", store.KindControl)
	check(t, st.Update(func(tx *store.Tx) error {
		_, err := tx.AdmitWindow(store.ChatStreamKey("teams", perfControl), control, nil, "")
		return err
	}))
	check(t, st.Update(func(tx *store.Tx) error { return tx.SetMeta("engine_mirror_initialized", "1") }))
	batch := make([]daemonSeed, 0, sourceBatch)
	files, bound := 0, 0
	cold := time.Now().Add(-time.Hour)
	wantBig := 0
	if big != "" {
		wantBig = bigFiles
	}
	check(t, filepath.WalkDir(env.SessionsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		if files > indexFiles+wantBig {
			return errors.New("extra daemon fixture files")
		}
		check(t, os.Chtimes(path, cold, cold))
		row := seedSession(t, env.SessionsDir, path, bindings)
		if row.chat != "" {
			bound++
			graph.SeedChat(row.chat, "Perf "+row.chat)
		}
		batch = append(batch, row)
		if len(batch) == cap(batch) {
			saveDaemonSeeds(t, st, env.WorkRoot, batch)
			batch = batch[:0]
		}
		return nil
	}))
	saveDaemonSeeds(t, st, env.WorkRoot, batch)
	if files != indexFiles+wantBig || bound != indexChats+wantBig {
		t.Fatalf("daemon fixture files=%d, bindings=%d", files, bound)
	}
	t.Logf("fixture: %d session files, %d work chats with bindings", files, bound)
}

func seedSession(t *testing.T, sessions, path string, bindings map[string]indexBinding) daemonSeed {
	t.Helper()
	info, err := transcript.Stat(path)
	check(t, err)
	rel, err := filepath.Rel(sessions, path)
	check(t, err)
	b := bindings[rel]
	large := strings.HasPrefix(rel, "--bench-big--/")
	r := daemonSeed{src: store.TranscriptSource{Path: path, State: store.SrcBaseline,
		Offset: info.Size, Size: info.Size, MTime: info.MTime.UnixMilli(), Inode: info.Inode}}
	if b.ChatID == "" && !large {
		_, name, found := strings.Cut(filepath.Base(path), "_")
		if !found || !strings.HasSuffix(name, ".jsonl") {
			t.Fatalf("invalid index fixture filename %s", path)
		}
		r.src.ThreadID = piagent.ThreadID(session.SessionID{Path: path, HeaderID: strings.TrimSuffix(name, ".jsonl")})
		return r
	}
	f, err := os.Open(path)
	check(t, err)
	defer func() { check(t, f.Close()) }()
	reader := bufio.NewReaderSize(f, maxHeader)
	header, err := reader.ReadSlice('\n')
	check(t, err)
	headerProof := bytes.Clone(header[:min(piProofBytes, len(header)-1)])
	var headerFields struct{ ID string }
	check(t, json.Unmarshal(header, &headerFields))
	if large {
		r.chat = "big-" + headerFields.ID
		r.src.Line = 1 + (info.Size-int64(len(header))+bigEntrySize-1)/bigEntrySize
	} else {
		r.chat = b.ChatID
		data, err := io.ReadAll(io.LimitReader(reader, 64<<10))
		check(t, err)
		if headerFields.ID != b.SessionID || len(data) == 64<<10 {
			t.Fatalf("invalid session fixture %s", path)
		}
		r.src.Line = 1 + int64(bytes.Count(data, []byte{'\n'}))
	}
	r.src.State = store.SrcTracking
	r.src.ThreadID = piagent.ThreadID(session.SessionID{Path: path, HeaderID: headerFields.ID})
	tail := make([]byte, min(info.Size, proofWindow))
	_, err = f.ReadAt(tail, info.Size-int64(len(tail)))
	check(t, err)
	r.proof = seedPiProof(t, info, r.src.Line, headerProof, tail)
	return r
}

func seedPiProof(t *testing.T, info transcript.FileInfo, line int64, header, tail []byte) store.MirrorCheckpoint {
	t.Helper()
	if len(tail) == 0 || tail[len(tail)-1] != '\n' {
		t.Fatal("fixture cursor does not end on a complete record")
	}
	last := bytes.LastIndexByte(tail[:len(tail)-1], '\n')
	if last < 0 {
		t.Fatal("fixture tail did not contain the final entry")
	}
	entry := tail[last+1 : len(tail)-1]
	var record session.Entry
	check(t, json.Unmarshal(entry, &record))
	head := entry[:min(piProofBytes, len(entry))]
	cp := session.Checkpoint{
		EntryID: record.ID, EntryStart: info.Size - int64(len(entry)+1),
		HeaderBytes: len(header), EntryHeadBytes: len(head),
		Header: sha256.Sum256(header), EntryHead: sha256.Sum256(head),
		Boundary: sha256.Sum256(tail[max(0, len(tail)-piProofBytes):]),
	}
	window, empty := sha256.Sum256(tail), sha256.Sum256(nil)
	return store.MirrorCheckpoint{
		Device: info.Device, ReadEnd: info.Size, Window: window[:], Context: empty[:],
		AnchorEnd: info.Size, AnchorLine: line, Anchor: transcript.EncodePiProof(cp),
	}
}

func saveDaemonSeeds(t *testing.T, st *store.Store, cwd string, batch []daemonSeed) {
	t.Helper()
	if len(batch) == 0 {
		return
	}
	check(t, st.Update(func(tx *store.Tx) error {
		sources := make([]store.TranscriptSource, len(batch))
		for i, row := range batch {
			var err error
			if row.chat != "" {
				row.src.ConvID, err = seedDaemonBinding(tx, row, cwd)
				if err != nil {
					return err
				}
			}
			sources[i] = row.src
		}
		ids, err := tx.UpsertSources(sources)
		if err != nil {
			return err
		}
		for i, row := range batch {
			if row.chat != "" {
				if err := tx.SetMirrorCheckpoint(ids[i], row.proof); err != nil {
					return err
				}
			}
		}
		return nil
	}))
}

func seedDaemonBinding(tx *store.Tx, row daemonSeed, cwd string) (int64, error) {
	id, err := tx.CreateConversation(store.NewConversation{
		Label: row.chat, Kind: store.KindWork, Channel: "teams", ExtChatID: row.chat, Title: "Perf " + row.chat, TitleSource: "user",
	})
	if err != nil {
		return 0, err
	}
	if err := tx.Bind(store.Thread{ConvID: id, ThreadID: row.src.ThreadID, Cwd: cwd, Model: "fake/probe"}); err != nil {
		return 0, err
	}
	_, err = tx.AdmitWindow(store.ChatStreamKey("teams", row.chat), id, nil, "")
	return id, err
}

func configureDaemonPi(t *testing.T, env *harness.Env, model *fakemodel.Server, load string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "p26b-")
	check(t, err)
	t.Cleanup(func() { check(t, os.RemoveAll(dir)) })
	env.Vars["XDG_RUNTIME_DIR"] = dir
	env.Vars["PIH_PERF_TICKS"] = "1"
	for _, key := range []string{"PIH_PI_ENTRY", "PIH_HOST_ENTRY"} {
		path := os.Getenv(key)
		if !filepath.IsAbs(path) {
			t.Fatalf("%s must point to the offline runtime", key)
		}
		_, err := os.Stat(path)
		check(t, err)
		env.Vars[key] = path
	}
	env.Vars["PI_OFFLINE"] = "1"
	if profile := os.Getenv("PIH_PERF_PROFILE_DIR"); profile != "" {
		env.Vars["PIH_PERF_PPROF"] = filepath.Join(profile, load+".cpu")
	}
	if traceDir := os.Getenv("PIH_PERF_TRACE_DIR"); traceDir != "" {
		env.Vars["PIH_PERF_TRACE"] = filepath.Join(traceDir, load+".trace")
	}
	models := fmt.Sprintf(`{"providers":{"fake":{"baseUrl":%q,"api":"openai-completions","apiKey":"fixture","models":[{"id":"probe","name":"Probe","input":["text"]}]}}}`, model.URL())
	settings := `{"defaultProvider":"fake","defaultModel":"probe","retry":{"enabled":false},"tuiMode":"fullscreen"}`
	check(t, os.WriteFile(filepath.Join(env.PiHome, "models.json"), []byte(models), 0600))
	check(t, os.WriteFile(filepath.Join(env.PiHome, "settings.json"), []byte(settings), 0600))
}

func verifyDaemonPi(t *testing.T, sut *harness.ProcessSUT, env *harness.Env, model *fakemodel.Server) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), daemonStartupLimit)
	defer cancel()
	const reply = "Pi workload ready"
	check(t, model.Enqueue(fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text(reply)}}))
	path := filepath.Join(env.SessionsDir, "probe.jsonl")
	header, err := json.Marshal(map[string]any{"type": "session", "version": 3, "id": "585e674f-2956-4363-a23d-3cd408c28d5a", "timestamp": "2025-01-01T00:00:00.000Z", "cwd": env.WorkRoot})
	check(t, err)
	check(t, os.WriteFile(path, append(header, '\n'), 0600))
	size := attach.Size{Columns: 100, Rows: 26}
	console, err := vtclient.New(size)
	check(t, err)
	link, err := app.OpenTerminal(ctx, filepath.Join(env.Vars["XDG_RUNTIME_DIR"], "pih"), path, size)
	if err != nil {
		t.Fatalf("launching real Pi: %v\n%s", err, sut.Output())
	}
	defer func() { check(t, link.Close()) }()
	done := make(chan error, 1)
	go func() {
		_, err := link.Relay(ctx, console, console.Resizes())
		done <- err
	}()
	check(t, console.Send(ctx, []byte("Readiness probe.\r")))
	waitPiReply(t, ctx, console, done, reply)
	check(t, console.Send(ctx, []byte{4}))
	select {
	case err := <-done:
		check(t, err)
	case <-ctx.Done():
		t.Fatalf("Pi terminal did not detach after readiness probe: %v\n%s", ctx.Err(), sut.Output())
	}
}

func waitPiReply(t *testing.T, ctx context.Context, console *vtclient.Terminal, done <-chan error, reply string) {
	t.Helper()
	for range daemonStartupLimit / time.Millisecond {
		if strings.Contains(strings.Join(console.Snapshot().Lines, "\n"), reply) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case err := <-done:
			t.Fatalf("Pi detached before the fake model reply: %v", err)
		case <-console.Updates():
		}
	}
	t.Fatal("Pi readiness probe exceeded its update limit")
}
