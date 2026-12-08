package scenarios

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
)

// cxp turns/active_writer_test.go
func TestActiveWriterOneNoticeNoRetry(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "ACTIVE-WRITER", harness.Options{
		Guarantees: []string{"R-32", "UX:F7"}, Budget: 120 * time.Second,
		Title: "active writer: one notice, no retry, the next prompt still works",
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, cwd := newWorkChat(s, control, "writer")
	warmActiveWriterChat(s, control.ID, work.ID)
	path := nativeWorkPath(s, work.ID)
	retireManagedPiWriter(s, path)
	writer := beginActivePiWriter(s, cwd, path)
	checkActivePiWriter(s, control.ID, work.ID, path, writer)
}

func TestActiveWriterOnResume(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "ACTIVE-WRITER-RESUME", harness.Options{
		Guarantees: []string{"R-32", "F-TRN-5", "UX:F7"}, Budget: 120 * time.Second,
		Title: "active writer at thread/resume (real 0.166 path): one notice, no retry, no new thread, next prompt works",
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, cwd := newWorkChat(s, control, "writer-resume")
	warmActiveWriterChat(s, control.ID, work.ID)
	path := nativeWorkPath(s, work.ID)
	s.StopSUT()
	writer := beginActivePiWriter(s, cwd, path)
	s.StartSUT()
	checkActivePiWriter(s, control.ID, work.ID, path, writer)
}

func warmActiveWriterChat(s *scenario, control, chat string) {
	s.T.Helper()
	warm := s.Token("warm")
	answerPrompt(s, chat, "First task "+warm, warm)
	awaitMessage(s, control, warm)
	waitOutboxSettled(s, entryStore(s))
}

// End the idle fixture host through its checkpoint protocol while Teams stays up.
func retireManagedPiWriter(s *scenario, path string) {
	s.T.Helper()
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	testOK(s.T, err)
	self := lease.Local(harness.MachineLabel, strings.TrimSpace(string(boot)))
	locks, err := sessionlease.New(filepath.Join(s.Env.PiHome, "sessions"), self, s.Opts.Now)
	testOK(s.T, err)
	meta, err := transcript.ReadMeta(path)
	testOK(s.T, err)
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(path+"\x00"+meta.HeaderID)))
	snap, err := locks.Inspect(key)
	testOK(s.T, err)
	if snap.State != sessionlease.Held || lease.ProcessGone(self, snap.Owner, snap.ClaimedAt) {
		return
	}
	ep := managedWriterEndpoint(s, snap.Owner.PID, path)
	ctx, cancel := context.WithTimeout(s.T.Context(), commandLimit)
	defer cancel()
	var status piagent.HostStatus
	s.Require("the managed Pi writer is idle", commandLimit, func() (bool, string) {
		status, err = piagent.CheckHost(ctx, ep)
		return err == nil && status.Idle, fmt.Sprint(err)
	})
	stopping, err := piagent.StopHostIfIdle(ctx, ep, status.Token)
	testOK(s.T, err)
	if !stopping {
		s.T.Fatal("the managed Pi writer became busy")
	}
	s.Require("the managed Pi writer released both session leases", commandLimit, func() (bool, string) {
		for _, k := range [...]string{path, key} {
			snap, err := locks.Inspect(k)
			if err != nil || snap.State == sessionlease.Held && !lease.ProcessGone(self, snap.Owner, snap.ClaimedAt) {
				return false, fmt.Sprint(snap.State, " pid ", snap.Owner.PID, " ", err)
			}
		}
		return true, "both leases available"
	})
}

func managedWriterEndpoint(s *scenario, pid int, session string) piagent.Endpoint {
	s.T.Helper()
	proc := fmt.Sprintf("/proc/%d", pid)
	raw, err := os.ReadFile(filepath.Join(proc, "cmdline"))
	testOK(s.T, err)
	args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	if len(args) < 5 || args[len(args)-2] != session || args[len(args)-1] != "--restore" {
		s.T.Fatal("the lease owner is not the managed host for this session")
	}
	socket := args[len(args)-5]
	if !strings.HasPrefix(socket, filepath.Join(s.Env.Vars["XDG_RUNTIME_DIR"], "pih")+string(os.PathSeparator)) {
		s.T.Fatal("the managed Pi writer socket is outside the test runtime directory")
	}
	env, err := os.ReadFile(filepath.Join(proc, "environ"))
	testOK(s.T, err)
	for _, item := range strings.Split(string(env), "\x00") {
		if token, ok := strings.CutPrefix(item, "PIH_HOST_TOKEN="); ok && token != "" {
			return piagent.Endpoint{Socket: socket, Token: token}
		}
	}
	s.T.Fatal("the managed Pi writer has no token")
	return piagent.Endpoint{}
}

type activePiWriter struct {
	input io.WriteCloser
	done  <-chan error
}

func beginActivePiWriter(s *scenario, cwd, path string) activePiWriter {
	s.T.Helper()
	entry, err := filepath.Abs("../../node/pi-launcher/src/main.ts")
	testOK(s.T, err)
	ctx, cancel := context.WithTimeout(s.T.Context(), 2*commandLimit)
	s.T.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, "node", entry, "--no-extensions", "--session", path, "--mode", "rpc")
	cmd.Dir = cwd
	cmd.Env = append(cmd.Environ(), "HOME="+s.Env.Home, "XDG_STATE_HOME="+s.Env.StateDir,
		"PI_CODING_AGENT_DIR="+s.Env.PiHome, "PIH_HOST_ID="+harness.MachineLabel, "PI_OFFLINE=1",
		"PIH_PI_ENTRY="+s.Opts.UserEnv["PIH_PI_ENTRY"], "PIH_OPEN_BIN="+requiredFile(s.T, binaryEnv))
	input, err := cmd.StdinPipe()
	testOK(s.T, err)
	ready := make(chan struct{})
	cmd.Stdout = &piRPCBarrier{ready: ready}
	cmd.Stderr = os.Stderr
	testOK(s.T, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	s.T.Cleanup(func() { cancel(); <-done })
	_, err = io.WriteString(input, "{\"type\":\"get_state\"}\n")
	testOK(s.T, err)
	select {
	case <-ready:
	case err := <-done:
		s.T.Fatalf("Pi RPC exited before reading the session: %v", err)
	case <-ctx.Done():
		s.T.Fatalf("Pi RPC did not read the session: %v", ctx.Err())
	}
	return activePiWriter{input, done}
}

type piRPCBarrier struct {
	buf   bytes.Buffer
	ready chan<- struct{}
}

func (b *piRPCBarrier) Write(data []byte) (int, error) {
	if b.ready == nil {
		return len(data), nil
	}
	const maxRPCState = 1 << 20
	if len(data) > maxRPCState-b.buf.Len() {
		return 0, fmt.Errorf("Pi RPC get_state response too large")
	}
	b.buf.Write(data)
	for i := 0; i < maxRPCState; i++ {
		end := bytes.IndexByte(b.buf.Bytes(), '\n')
		if end < 0 {
			break
		}
		line := b.buf.Next(end + 1)
		var reply struct {
			Command string
			Success bool
		}
		if json.Unmarshal(line, &reply) == nil && reply.Command == "get_state" && reply.Success {
			close(b.ready)
			b.ready = nil
			break
		}
	}
	return len(data), nil
}

func checkActivePiWriter(s *scenario, control, chat, path string, writer activePiWriter) {
	s.T.Helper()
	held := s.Token("busy")
	pollAfter(s, chat)
	post(s, chat, "Second task "+held)
	msg, ok := s.WaitSUTMessage(chat, "read-only", commandLimit)
	if !ok {
		s.T.Fatal("the busy writer notice was not sent")
	}
	notice := msg.PlainText()
	pollAfter(s, chat)
	s.Check("one busy writer notice without local IDs", countIn(s, chat, "read-only") == 1 &&
		!strings.Contains(notice, path) && !strings.Contains(notice, filepath.Base(path)), "1 redacted notice", notice)
	s.Check("the held request does not run on another session", countPrompts(s, held) == 0, "0", fmt.Sprint(countPrompts(s, held)))
	enqueue(s, fakemodel.Text(answerFor(held)))
	testOK(s.T, writer.input.Close())
	testOK(s.T, <-writer.done)
	awaitMessage(s, chat, answerFor(held))
	awaitMessage(s, control, held)
	assertSingleFinal(s, chat, held)
	s.Check("the queued request runs once after the writer exits", countPrompts(s, held) == 1, "1 call", fmt.Sprint(countPrompts(s, held)))
	next := s.Token("next")
	answerPrompt(s, chat, "Next task "+next, next)
	awaitMessage(s, control, next)
	s.Check("the notice is not repeated", countIn(s, chat, "read-only") == 1, "1 notice", fmt.Sprint(countIn(s, chat, "read-only")))
	s.Check("the following request continues the original session", nativeWorkPath(s, chat) == path && countPrompts(s, next) == 1,
		path, nativeWorkPath(s, chat))
}

func nativeWorkPath(s *scenario, chat string) string {
	s.T.Helper()
	db, err := openMirrorStore(s)
	testOK(s.T, err)
	defer func() { testOK(s.T, db.Close()) }()
	var key string
	testOK(s.T, db.QueryRowContext(s.Ctx(), "SELECT thread_id FROM threads JOIN conversations ON conversations.id=threads.conv_id WHERE ext_chat_id=?", chat).Scan(&key))
	raw, err := base64.RawURLEncoding.DecodeString(key)
	testOK(s.T, err)
	path, _, ok := strings.Cut(string(raw), "\x00")
	if !ok || !filepath.IsAbs(path) {
		s.T.Fatalf("invalid Pi session key %q", key)
	}
	return path
}

func appendToPiLeaf(s *scenario, path, prompt, answer string) {
	s.T.Helper()
	parent := piLeafID(s, path)
	at := s.Opts.Now()
	for i, text := range [...]string{prompt, answer} {
		id := fmt.Sprintf("face%04x", int(at.Add(time.Duration(i)).UnixNano()&0xffff))
		record, kind := seedLocalMessage(at, id, parent, text, i)
		appendPiBytes(s, path, encodePiEntry(s, record))
		s.TrackHistory(path, harness.HistoryRecord{At: at, Kind: kind, Text: text})
		parent = id
	}
}

func piLeafID(s *scenario, path string) string {
	s.T.Helper()
	raw, err := readDocument(path)
	testOK(s.T, err)
	parent := ""
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		var row struct{ ID string }
		testOK(s.T, json.Unmarshal([]byte(line), &row))
		if row.ID != "" && !strings.Contains(line, "\"type\":\"session\"") {
			parent = row.ID
		}
	}
	return parent
}

// cxp turns/codex_config_test.go
func TestPiConfigChangeAppliesNextTurn(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "CODEX-CONFIG", harness.Options{
		Guarantees: []string{"R-24", "F-TRN-12"}, Budget: 115 * time.Second,
		Title: "an MCP server added to config.toml while a turn runs: that turn finishes undisturbed, the next turn sees it on a fresh app-server, no helper restart",
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, dir := newWorkChat(s, control, "config")
	// Pi's project instructions exercise the same reload boundary as the cxp fixture's MCP settings.
	file := filepath.Join(dir, ".pi", "APPEND_SYSTEM.md")
	testOK(t, os.MkdirAll(filepath.Dir(file), 0o700))
	const alpha, beta = "config-alpha-fixture", "config-beta-fixture"
	testOK(t, os.WriteFile(file, []byte(alpha+"\n"), 0o600))
	first := s.Token("cfg1")
	answer := "MCP servers: alpha (" + first + ")"
	enqueue(s, fakemodel.Text(answer))
	post(s, work.ID, "Which MCP servers do you have? "+first)
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, control.ID, first)
	s.Check("initial Pi request sees original instructions", strings.Contains(modelRequest(s, 1).Body, alpha), alpha, clip(modelRequest(s, 1).Body, 400))
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	running := s.Token("cfg2")
	answer = "MCP servers: alpha (" + running + ")"
	enqueue(s, gate, fakemodel.Text(answer))
	post(s, work.ID, "A longer task "+running)
	awaitBarrier(s, gate)
	testOK(t, os.WriteFile(file, []byte(beta+"\n"), 0o600))
	held := modelRequest(s, 2)
	s.Check("in-flight Pi request retains its starting configuration", s.Model.InFlight() == 1 &&
		strings.Contains(held.Body, alpha) && !strings.Contains(held.Body, beta), alpha, clip(held.Body, 400))
	gate.Release()
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, control.ID, running)
	next := s.Token("cfg3")
	answer = "MCP servers: alpha, beta (" + next + ")"
	enqueue(s, fakemodel.Text(answer))
	post(s, work.ID, "Which MCP servers now? "+next)
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, control.ID, next)
	newCall := modelRequest(s, 3)
	s.Check("next request uses the new Pi instructions", strings.Contains(newCall.Body, beta), beta, clip(newCall.Body, 400))
	onceEach(s, work.ID, "next turn", answer)
	s.Check("configuration change needs no helper restart", countIn(s, control.ID, "restarted") == 0, "0", lastSUT(s, control.ID))
}

// cxp turns/codex_lost_test.go
func TestPiLostCompletionAndCrash(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "CODEX-LOST", harness.Options{
		Guarantees: []string{"R-2", "R-5", "R-32", "R-33"}, Budget: 130 * time.Second,
		Title: "Codex drops turn/completed in one chat and its app-server dies mid-turn in another: answered once / interrupted once, never re-run, same thread next",
	})
	modelCount(s, 4)
	control := readyControlChat(s)
	a, _ := newWorkChat(s, control, "lostcallback")
	b, _ := newWorkChat(s, control, "codexcrash")
	finished, crashed := s.Token("lost"), s.Token("crash")
	finishGate, crashGate := fakemodel.NewBarrier(), fakemodel.NewBarrier()
	defer finishGate.Release()
	defer crashGate.Release()
	enqueue(s, finishGate, fakemodel.Text(answerFor(finished)))
	post(s, a.ID, "Finish quietly "+finished)
	awaitBarrier(s, finishGate)
	enqueue(s, crashGate)
	post(s, b.ID, "Crash in the middle "+crashed)
	awaitBarrier(s, crashGate)
	aPath, bPath := nativeWorkPath(s, a.ID), nativeWorkPath(s, b.ID)
	crashBeforeCompletedCallback(s, aPath, finishGate)
	s.StartSUT()
	awaitMessage(s, a.ID, answerFor(finished))
	awaitMessage(s, control.ID, finished)
	awaitMessage(s, b.ID, "Pi request interrupted")
	assertInterrupted(s, b.ID)
	nextA, nextB := s.Token("nexta"), s.Token("nextb")
	checkRecoveredTurn(s, control.ID, b.ID, bPath, nextB)
	checkRecoveredTurn(s, control.ID, a.ID, aPath, nextA)
	assertSingleFinal(s, a.ID, finished)
	s.Check("old attempts are never replayed", countPrompts(s, finished) == 1 && countPrompts(s, crashed) == 1 &&
		len(answerPosts(s, a.ID, finished)) == 1, "one call each and one final POST", fmt.Sprint(s.RequestTail(10)))
}

func crashBeforeCompletedCallback(s *scenario, path string, finish *fakemodel.Barrier) {
	s.T.Helper()
	// The native Pi host can finish writing while the Teams helper is stopped.
	testOK(s.T, harness.FreezeOutsideStoreWrite(s.SUT, entryStore(s)))
	defer harness.Thaw(s.SUT)
	finish.Release()
	s.Require("Pi records a completed run while the Teams helper is stopped", commandLimit, func() (bool, string) {
		tree, err := pitranscript.ReadTree(s.Ctx(), path)
		if err != nil {
			return false, err.Error()
		}
		final, err := tree.ForkPoint("")
		return err == nil && final != "", fmt.Sprint(final, " ", err)
	})
	s.CrashSUT()
}

func checkRecoveredTurn(s *scenario, control, chat, path, next string) {
	s.T.Helper()
	answerPrompt(s, chat, "Next question "+next, next)
	awaitMessage(s, control, next)
	assertSingleFinal(s, chat, next)
	s.Check("continue the same Pi session after recovery", nativeWorkPath(s, chat) == path, path, nativeWorkPath(s, chat))
}
