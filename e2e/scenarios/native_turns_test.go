package scenarios

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp turns/active_writer_test.go
func TestActiveWriterOneNoticeNoRetry(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "ACTIVE-WRITER", harness.Options{
		Guarantees: []string{"R-32", "UX:F7"}, Budget: 120 * time.Second,
		Title: "a native Pi writer excludes a second writer; the next request resumes the same session",
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	waitMirrorReady(s)
	before := knownChats(s)
	warm := "Existing Pi answer " + s.Token("warm")
	local := seedLivePiSession(s, 1, "active-writer", "", "Before another writer opens the session", warm)
	work := waitNewWorkChat(s, before, "the existing Pi session is mirrored")
	awaitMessage(s, work.ID, warm)
	writer := beginActivePiWriter(s, s.Env.WorkDir(t, "active-writer"), local.path)
	checkActivePiWriter(s, control.ID, work.ID, local.path, writer)
}

func TestActiveWriterOnResume(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "ACTIVE-WRITER-RESUME", harness.Options{
		Guarantees: []string{"R-32", "F-TRN-5", "UX:F7"}, Budget: 120 * time.Second,
		Title: "a restarted daemon cannot resume a session while an unbridged Pi holds the writer lease",
	})
	modelCount(s, 4)
	control := readyControlChat(s)
	work, cwd := newWorkChat(s, control, "writer-resume")
	askWork(s, control.ID, work.ID, "warm")
	path := nativeWorkPath(s, work.ID)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	writer := beginActivePiWriter(s, cwd, path)
	s.StartSUT()
	checkActivePiWriter(s, control.ID, work.ID, path, writer)
}

type activePiWriter struct {
	child *unbridgedPi
	gate  *fakemodel.Barrier
}

func beginActivePiWriter(s *scenario, cwd, path string) activePiWriter {
	s.T.Helper()
	local := s.Token("active")
	gate := fakemodel.NewBarrier()
	s.T.Cleanup(gate.Release)
	enqueue(s, gate, fakemodel.Text(answerFor(local)))
	child := startUnbridgedPi(s, cwd, path, local)
	awaitUnbridgedRequest(s, child, gate)
	return activePiWriter{child, gate}
}

func checkActivePiWriter(s *scenario, control, chat, path string, writer activePiWriter) {
	s.T.Helper()
	held := s.Token("held")
	pollAfter(s, chat)
	post(s, chat, "Request for busy session "+held)
	msg, _ := s.WaitSUTMessage(chat, "read-only", commandLimit)
	notice := msg.PlainText()
	pollAfter(s, chat)
	s.Check("one busy writer notice without local IDs", countIn(s, chat, "read-only") == 1 &&
		!strings.Contains(notice, path) && !strings.Contains(notice, filepath.Base(path)), "1 redacted notice", notice)
	s.Check("the held request does not run on another session", countPrompts(s, held) == 0, "0", fmt.Sprint(countPrompts(s, held)))
	enqueue(s, fakemodel.Text(answerFor(held)))
	writer.gate.Release()
	<-writer.child.done
	testOK(s.T, writer.child.err)
	awaitMessage(s, chat, answerFor(held))
	assertSingleFinal(s, chat, held)
	next := askWork(s, control, chat, "after")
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
		Guarantees: []string{"R-2", "R-32", "R-33"}, Budget: 130 * time.Second,
		Title: "recover a settled Pi final once and report a distinct crashed turn without replaying it",
	})
	modelCount(s, 4)
	control := readyControlChat(s)
	a, _ := newWorkChat(s, control, "completion-lost")
	b, _ := newWorkChat(s, control, "host-crashed")
	finished, crashed := s.Token("lost"), s.Token("crashed")
	fault := s.Graph.AddFault(fakegraph.Fault{Name: "settled-final-held", Method: "POST", ChatID: a.ID,
		Kind: fakegraph.FaultAcceptedHold, Times: 1, Match: answerPostMatcher(finished)})
	enqueue(s, fakemodel.Text(answerFor(finished)))
	post(s, a.ID, "A turn with a lost completion "+finished)
	s.Require("final accepted but unconfirmed", commandLimit, func() (bool, string) {
		return fault.Fired() == 1 && countIn(s, a.ID, answerFor(finished)) == 1, fmt.Sprint(fault.Fired())
	})
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate)
	post(s, b.ID, "A turn that is interrupted "+crashed)
	awaitBarrier(s, gate)
	aPath, bPath := nativeWorkPath(s, a.ID), nativeWorkPath(s, b.ID)
	s.CrashSUT()
	s.StartSUT()
	awaitMessage(s, b.ID, "Pi request interrupted")
	assertInterrupted(s, b.ID)
	for i, chat := range [...]string{a.ID, b.ID} {
		next := askWork(s, control.ID, chat, "next"+fmt.Sprint(i))
		assertSingleFinal(s, chat, next)
		s.Check("continue the same Pi session after recovery", nativeWorkPath(s, chat) == [...]string{aPath, bPath}[i], "unchanged path", nativeWorkPath(s, chat))
	}
	assertSingleFinal(s, a.ID, finished)
	s.Check("old attempts are never replayed", countPrompts(s, finished) == 1 && countPrompts(s, crashed) == 1 &&
		len(answerPosts(s, a.ID, finished)) == 1, "one call each and one final POST", fmt.Sprint(s.RequestTail(10)))
}
