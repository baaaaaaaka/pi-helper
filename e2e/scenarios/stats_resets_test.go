package scenarios

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/stats_test.go. Pi records per-message usage and identifies
// a fork with parentSession in its session header.
func TestStatsResetEpochsAndForkChild(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "STATS-RESETS", harness.Options{
		Guarantees: []string{"F-STA-1", "R-42", "UX:H2"},
		Title:      "`helper stats` totals across 35 counter resets and a subagent fork equal the hand-computed values",
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	work, cwd := newStatsWorkChat(s, control.ID)
	first := askWork(s, control.ID, work.ID, "first")
	path := nativeWorkPath(s, work.ID)
	db := entryStore(s)
	waitOutboxSettled(s, db)
	s.StopSUT()
	addStatsUsage(s, first)
	main, child := seedStatsFork(s, path, cwd, db)
	s.StartSUT()
	pollAfter(s, work.ID)
	st := expectCommand(s, work.ID, "helper stats", "STATS: Pi tokens")
	for _, want := range []string{"🧠 MAIN AGENT", thousands(main), "🧩 SUBAGENTS (1)", thousands(child),
		"🧮 TOTAL (MAIN + SUBAGENTS)", thousands(main + child), "fake/probe", "fake/quick", "fake/large", "38.0%", "$0.02"} {
		s.Check("the native report includes "+want, strings.Contains(st, want), want, clip(st, 1500))
	}
	s.Check("the inherited fork prefix is not counted twice", !strings.Contains(st, thousands(2*main+child)),
		"no double-counted total", clip(st, 900))
	all := expectCommand(s, control.ID, "stats", "Scope: all Work chats", "Work chats with token usage: 1 of 1")
	s.Check("control stats show the same Work chat total", inOrder(all, "s001", thousands(main+child)), thousands(main+child), clip(all, 1200))
}

func newStatsWorkChat(s *scenario, control string) (fakegraph.ChatInfo, string) {
	s.T.Helper()
	dir := s.Env.WorkDir(s.T, "resets")
	before, from := knownChats(s), s.Graph.LastSeq()
	post(s, control, "new "+dir)
	work := waitNewWorkChat(s, before, "statistics Work chat")
	awaitMessage(s, work.ID, "Work chat is ready")
	// The initial list can finish before the ready announcement arrives.
	if _, ok := s.WaitPolled(work.ID, from, commandLimit); !ok {
		s.T.FailNow()
	}
	return work, dir
}

func seedStatsFork(s *scenario, path, cwd, db string) (int64, int64) {
	s.T.Helper()
	const pairs = 35
	main, parent := int64(1280), piLeafID(s, path)
	for e := 0; e < pairs; e++ {
		model, effort := "large", "high"
		if e%5 == 4 {
			model, effort = "quick", "low"
		}
		parent = appendStatsEffort(s, path, parent, effort, e)
		for k := 0; k < 2; k++ {
			in, out := 1000+e, 50+k
			id := fmt.Sprintf("e0c0%04x", 2*e+k)
			appendStatsMessage(s, path, id, parent, model, in, out, 400, 3*e+k+1)
			main += int64(in + out)
			parent = id
		}
	}
	history, err := readDocument(path)
	testOK(s.T, err)
	_, prefix, ok := strings.Cut(history, "\n")
	if !ok {
		s.T.Fatal("Pi session has no records after its header")
	}
	const forkID = "019e2e00-0000-7000-8000-00000000c41d"
	at := s.Opts.Now().Add((3 * pairs) * time.Second)
	fork := filepath.Join(filepath.Dir(path), at.UTC().Format("2006-01-02T15-04-05.000Z")+"_"+forkID+".jsonl")
	header := encodePiEntry(s, map[string]any{"type": "session", "version": 3, "id": forkID,
		"cwd": cwd, "timestamp": at.UTC().Format(time.RFC3339Nano), "parentSession": path})
	testOK(s.T, os.WriteFile(fork, append(header, prefix...), 0o600))
	parent = appendStatsEffort(s, fork, parent, "low", pairs)
	var own int64
	for k := 0; k < 3; k++ {
		id := fmt.Sprintf("c41d%04x", k)
		appendStatsMessage(s, fork, id, parent, "large", 700+k, 20, 100, 3*pairs+k+1)
		own += int64(720 + k)
		parent = id
	}
	// The fork is a subagent fixture with no Work chat of its own.
	// Stats still finds the fork via its native session header.
	thread := base64.RawURLEncoding.EncodeToString([]byte(fork + "\x00" + forkID))
	_, err = openEntryFixture(s, db).ExecContext(s.Ctx(),
		"INSERT INTO transcript_sources(path,thread_id,state,offset,line,size,mtime,updated_at) VALUES(?,?,'ignored',0,0,0,0,?)",
		fork, thread, s.Opts.Now().UnixMilli())
	testOK(s.T, err)
	return main, own
}

func appendStatsEffort(s *scenario, path, parent, effort string, position int) string {
	id := fmt.Sprintf("e117%04x", position)
	at := s.Opts.Now().Add(time.Duration(3*position+1) * time.Second)
	record := map[string]any{"type": "thinking_level_change", "id": id, "parentId": parent, "timestamp": at, "thinkingLevel": effort}
	appendPiBytes(s, path, encodePiEntry(s, record))
	return id
}

func appendStatsMessage(s *scenario, path, id, parent, model string, in, out, cached, sequence int) {
	at := s.Opts.Now().Add(time.Duration(sequence+1) * time.Second)
	record, _ := seedLocalMessage(at, id, parent, "stats fixture "+id, 1)
	message := record["message"].(map[string]any)
	// A Pi assistant call can record usage without user-visible text.
	message["content"] = []map[string]string{{"type": "thinking", "thinking": "usage fixture " + id}}
	message["provider"], message["model"] = "fake", model
	message["usage"] = map[string]any{"input": in - cached, "output": out, "cacheRead": cached,
		"cacheWrite": 0, "totalTokens": in + out, "cost": map[string]float64{"input": 0, "output": 0, "total": 0}}
	appendPiBytes(s, path, encodePiEntry(s, record))
}

// thousands is carried over from the frozen cxp scenario.
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
