package scenarios

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp dashboard/import_test.go
func TestImportTwiceAndAgainInANewChat(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "dashboard", "IMPORT-AGAIN", harness.Options{
		Guarantees: []string{"F-MIR-5", "F-MIR-6", "F-CTL-5"},
		Title:      "a second continue / publish-history posts nothing twice; a closed session continued anew gets its history once",
		Budget:     3 * time.Minute, NoStart: true,
	})
	texts := []string{"Sketch the parser", "Parser sketched", "Add error recovery", "Recovery added"}
	local := seedLocalSession(s, 1, s.Env.WorkDir(t, "again"), historyStart(), texts...)
	s.StartSUT()
	control := readyControlChat(s)
	first := importFromCommand(s, control.ID, "continue "+local.id, "s001")
	expectCommand(s, control.ID, "continue "+local.id, "Already published as s001", "No new local history was imported.")
	checkPublishHistory(s, first.ID)
	checkImportedOnce(s, first.ID, texts...)

	token := s.Token("teams-turn")
	answerPrompt(s, first.ID, "Please answer "+token, token)
	awaitMessage(s, control.ID, "Request: Please answer "+token)
	expectCommand(s, first.ID, "helper close", "Session closed.")
	second := importFromCommand(s, control.ID, "continue "+local.id, "s002")
	checkImportedOnce(s, second.ID, append(texts, "Please answer "+token, answerFor(token), "Import complete")...)
	checkImportedOnce(s, first.ID, "Sketch the parser", "Recovery added")
	modelCount(s, 1)
}

func checkPublishHistory(s *scenario, work string) {
	expectCommand(s, work, "helper publish-history", "No new visible local Pi history needed to be imported.")
	expectCommand(s, work, "helper publish-history full", "Full local Pi history is now up to date in this chat.")
	expectCommand(s, work, "helper publish-history full", "Full local Pi history is already published to this chat.")
	expectCommand(s, work, "!ph everything", "Usage: helper publish-history imports the pending backlog")
}

func TestImportSurvivesACrash(t *testing.T) {
	harness.Parallel(t)
	const turns = 40
	s := newScenario(t, "dashboard", "IMPORT-CRASH", harness.Options{
		Guarantees: []string{"F-MIR-5", "R-2"},
		Title:      "kill -9 in the middle of a history import, with a record accepted by Teams and unrecorded; after the restart every record is posted exactly once",
		Budget:     4 * time.Minute, Interval: 500 * time.Millisecond, NoStart: true,
	})
	var texts []string
	for i := 1; i <= turns; i++ {
		texts = append(texts, fmt.Sprintf("Long session prompt number %02d", i), fmt.Sprintf("Long session answer number %02d", i))
	}
	local := seedLocalSession(s, 1, s.Env.WorkDir(t, "long"), historyStart(), texts...)
	const held = "Long session answer number 05"
	matches := func(r fakegraph.Request) bool { return strings.Contains(r.Body, held) }
	hold := s.Graph.AddFault(fakegraph.Fault{Name: "import-record-accepted-hold", Kind: fakegraph.FaultAcceptedHold, Method: "POST", Times: 1, Match: matches})
	s.StartSUT()
	control := readyControlChat(s)
	before := knownChats(s)
	post(s, control.ID, "continue "+local.id)
	work := waitNewWorkChat(s, before, "the import's chat")
	s.Require("a record of the import is accepted by Teams and held", commandLimit, func() (bool, string) {
		return hold.Fired() == 1 && len(s.SUTMessagesContaining(work.ID, held)) == 1, fmt.Sprintf("fired=%d", hold.Fired())
	})
	posted, complete := len(s.SUTMessagesContaining(work.ID, "Long session")), len(s.SUTMessagesContaining(work.ID, "Import complete"))
	s.Check("the kill comes in the middle of the import", posted < 2*turns && complete == 0, "partial import", fmt.Sprint(posted, complete))
	s.CrashSUT()
	s.StartSUT()
	if _, ok := s.WaitSUTMessage(work.ID, "Import complete", 2*time.Minute); !ok {
		t.FailNow()
	}
	awaitMessage(s, control.ID, "Published local Pi session as s001")
	checkImportedOnce(s, work.ID, append(texts, "Work chat created: s001", "Import complete")...)
	checkImportedOnce(s, control.ID, "Published local Pi session as s001", "Delivery unconfirmed in s001")
	count := 0
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Method: "POST", ChatID: work.ID}) {
		if matches(r) {
			count++
		}
	}
	s.Check("the held record is never posted again", count == 1, "1 POST", fmt.Sprint(count))
	modelCount(s, 0)
}

func historyStart() time.Time { return time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC) }

// cxp restart/r09_mirror_test.go
func TestMirrorTUIAndOfflineCatchUp(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "restart", "R-9-10", harness.Options{
		Guarantees: []string{"R-9", "R-10", "R-2", "R-34", "F-MIR-1", "F-MIR-4"},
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
	checkImportedOnce(s, work.ID, "Looking into it", p2, a1, a2, p3, a3)
	checkImportedOnce(s, down.ID, a4)
	modelCount(s, 0)
}

func seedLivePiSession(s *scenario, index int, dir, progress, prompt, answer string) localSession {
	s.T.Helper()
	at := time.Now().UTC()
	local := seedLocalSessionWithProgress(s, index, s.Env.WorkDir(s.T, dir), at, progress, prompt, answer)
	testOK(s.T, os.Chtimes(local.path, at, at))
	return local
}

func appendPiTurn(s *scenario, path string, previous int, prompt, answer string) {
	appendPiRecords(s, path, previous, prompt, "", answer)
}

func appendPiRecords(s *scenario, path string, previous int, prompt, progress, answer string) {
	s.T.Helper()
	body, evidence := piTurnRecords(s.T, previous, prompt, progress, answer)
	appendPiBytes(s, path, body)
	s.TrackHistory(path, evidence...)
}

func piTurnRecords(t *testing.T, previous int, prompt, progress, answer string) ([]byte, []harness.HistoryRecord) {
	t.Helper()
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	at := time.Now().UTC()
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
		testOK(t, encoder.Encode(record))
		evidence = append(evidence, harness.HistoryRecord{At: at, Kind: role, Text: text})
	}
	return body.Bytes(), evidence
}

func appendPiBytes(s *scenario, path string, body []byte) {
	s.T.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	testOK(s.T, err)
	_, err = f.Write(body)
	testOK(s.T, err)
	testOK(s.T, f.Close())
}
