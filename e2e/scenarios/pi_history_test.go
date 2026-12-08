package scenarios

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

func historyStart() time.Time { return time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC) }

// cxp restart/r09_mirror_test.go
func TestR09_R10_MirrorTUIRollout(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "restart", "R-9-10", harness.Options{
		Guarantees: []string{"R-9", "R-10", "R-2", "R-34", "F-MIR-1", "F-MIR-4", "UX:附录A/追平与镜像"},
		Title:      "TUI rollout mirrored once; incremental catch-up after stop; down-time session discovered",
		Budget:     150 * time.Second,
	})
	control := readyControlChat(s)
	waitMirrorReady(s)
	before := knownChats(s)
	p1, a1 := "Local question "+s.Token("tuiprompt1"), "Local answer "+s.Token("tuianswer1")
	local := seedLivePiSession(s, 1, "r09-tui-1", "Looking into it", p1, a1)
	work := waitNewWorkChat(s, before, "the live local session is detected")
	awaitMessage(s, work.ID, a1)
	s.Check("exactly one work chat was created", len(knownChats(s)) == len(before)+1, "one new chat", fmt.Sprint(len(knownChats(s))-len(before)))
	p2, a2 := "Second local question "+s.Token("tuiprompt2"), "Second local answer "+s.Token("tuianswer2")
	appendPiTurn(s, local.path, 3, p2, a2)
	awaitMessage(s, work.ID, a2)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()

	p3, a3 := "Third local question "+s.Token("tuiprompt3"), "Third local answer "+s.Token("tuianswer3")
	appendPiTurn(s, local.path, 5, p3, a3)
	p4, a4 := "Created while helper was down "+s.Token("downprompt"), "Down answer "+s.Token("downanswer")
	before = knownChats(s)
	seedLivePiSession(s, 2, "r09-tui-down", "", p4, a4)
	s.StartSUT()
	down := waitNewWorkChat(s, before, "the offline local session is discovered")
	awaitMessage(s, down.ID, a4)
	awaitMessage(s, work.ID, a3)
	awaitMessage(s, control.ID, "New local Pi chats")
	awaitMessage(s, control.ID, p4)
	s.Check("a session created while down has a different work chat", down.ID != work.ID, "different chats", down.ID)
	assertLocalTurns(s, work.ID, []string{p1, a1, p2, a2, p3, a3})
	checkImportedOnce(s, work.ID, "Looking into it", p2, a1, a2, p3, a3)
	checkImportedOnce(s, down.ID, a4)
	modelCount(s, 0)
}

func seedLivePiSession(s *scenario, index int, dir, progress, prompt, answer string) localSession {
	s.T.Helper()
	at := s.Opts.Now().UTC()
	local := seedLocalSessionWithProgress(s, index, s.Env.WorkDir(s.T, dir), at, progress, prompt, answer)
	testOK(s.T, os.Chtimes(local.path, at, at))
	return local
}

func appendPiTurn(s *scenario, path string, previous int, prompt, answer string) {
	appendPiRecords(s, path, previous, prompt, "", answer)
}

func appendPiRecords(s *scenario, path string, previous int, prompt, progress, answer string) {
	s.T.Helper()
	body, evidence := piTurnRecords(s, previous, prompt, progress, answer)
	appendPiBytes(s, path, body)
	s.TrackHistory(path, evidence...)
}

func piTurnRecords(s *scenario, previous int, prompt, progress, answer string) ([]byte, []harness.HistoryRecord) {
	s.T.Helper()
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	at := s.Opts.Now().UTC()
	texts := []string{prompt, answer}
	if progress != "" {
		texts = []string{prompt, progress, answer}
	}
	var evidence []harness.HistoryRecord
	for i, text := range texts {
		id := fmt.Sprintf("%08x", previous+i+1)
		parent := fmt.Sprintf("%08x", previous+i)
		record, role := seedLocalMessage(at, id, parent, text, min(i, 1))
		if progress != "" && i == 1 {
			record["message"].(map[string]any)["stopReason"] = "toolUse"
			role = "commentary"
		}
		testOK(s.T, encoder.Encode(record))
		evidence = append(evidence, harness.HistoryRecord{At: at, Kind: role, Text: text})
	}
	return body.Bytes(), evidence
}
