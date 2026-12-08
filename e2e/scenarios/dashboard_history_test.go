package scenarios

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const maxFixtureMessages = 100

// cxp dashboard/flow_test.go
func TestDashboardContinue(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "dashboard", "DASH-FLOW", harness.Options{
		Guarantees: []string{"F-CTL-3", "F-CTL-5", "F-CTL-6", "F-MIR-5", "F-WRK-3", "UX:G2"},
		Title:      "workspaces, sessions, number selection, details, continue with history import, status list, open",
		Budget:     3 * time.Minute,
		NoStart:    true,
	})
	alpha, beta := s.Env.WorkDir(t, "alpha"), s.Env.WorkDir(t, "beta")
	base := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	old := seedLocalSession(s, 1, alpha, base, "Plan the alpha release", "Release plan drafted", "List the open risks", "Three risks remain")
	seedLocalSession(s, 2, alpha, base.Add(2*time.Hour), "Fix the alpha login bug", "Login bug fixed")
	seedLocalSession(s, 3, beta, base.Add(time.Hour), "Write the beta docs", "Docs written")
	s.StartSUT()
	control := readyControlChat(s)
	checkDashboardLists(s, control.ID, old.id)
	expectCommand(s, control.ID, "s", "Reply with a number to continue a session in Teams.")
	work := importFromCommand(s, control.ID, "2", "s001")
	checkImportedOnce(s, work.ID, "Work chat created: s001", "Plan the alpha release", "Release plan drafted",
		"List the open risks", "Three risks remain", "Import complete")
	n := len(s.SUTMessagesContaining(work.ID, "Fix the alpha login bug"))
	s.Check("only the selected session is imported", n == 0, "0 unrelated messages", fmt.Sprint(n))

	expectCommand(s, control.ID, "st", "Active Work chats", "Plan the alpha release", "Session: s001")
	expectCommand(s, control.ID, "s", "Reply with a number to continue a session in Teams.", "Session: active")
	expectCommand(s, control.ID, "o 2", "s001 [active]")
	expectCommand(s, control.ID, "continue "+old.id, "No new local history was imported.")
	expectCommand(s, control.ID, "d s001", "Session: s001")
	checkImportedContinuation(s, control.ID, work, old.path)
}

func checkDashboardLists(s *scenario, chat, session string) {
	ws := expectCommand(s, chat, "p", "📁 Workspaces")
	if !strings.Contains(ws, "Reply with a number to open a workspace.") {
		s.T.Fatalf("workspace list omitted all Pi fixtures: %s", clip(ws, 400))
	}
	s.Check("workspace number 1 is the most recent and appears last", orderedPair(ws, "2. beta", "1. alpha"), "2. beta, then 1. alpha", clip(ws, 400))
	list := expectCommand(s, chat, "1", "Reply with a number to continue a session in Teams.")
	s.Check("session number 1 is the most recent and appears last", orderedPair(list, "2. Plan the alpha release", "1. Fix the alpha login bug"),
		"2. Plan…, then 1. Fix…", clip(list, 400))
	expectCommand(s, chat, "9", "That number is not in the current list.")
	expectCommand(s, chat, "2", "I do not have a current list yet.")
	expectCommand(s, chat, "s", "Reply with a number to continue a session in Teams.")
	expectCommand(s, chat, "d 2", "Local Pi session", "Title: Plan the alpha release", "Teams chat: not published", "Pi session ID: "+session)
	expectCommand(s, chat, "o 1", "I do not have a current list yet.")
}

func orderedPair(text, first, second string) bool {
	left, right := strings.Index(text, first), strings.Index(text, second)
	return left >= 0 && right > left
}

func importFromCommand(s *scenario, control, command, label string) fakegraph.ChatInfo {
	before := knownChats(s)
	post(s, control, command)
	work := waitNewWorkChat(s, before, "work chat imported as "+label)
	awaitMessage(s, work.ID, "Import complete. This chat is ready; reply here to continue the Pi session.")
	awaitMessage(s, control, "Published local Pi session as "+label)
	pollAfter(s, work.ID)
	return work
}

func checkImportedOnce(s *scenario, work string, texts ...string) {
	s.T.Helper()
	for _, text := range texts {
		count := 0
		for _, msg := range s.SUTMessagesContaining(work, text) {
			if !strings.Contains(msg.PlainText(), "Imported Pi session history") {
				count++
			}
		}
		s.Check("imported once: "+text, count == 1, "one message", fmt.Sprint(count))
	}
}

func checkImportedContinuation(s *scenario, control string, work fakegraph.ChatInfo, path string) {
	s.T.Helper()
	token := s.Token("continued")
	answerPrompt(s, work.ID, "Please answer "+token, token)
	awaitMessage(s, control, "Request: Please answer "+token)
	body, err := readDocument(path)
	testOK(s.T, err)
	s.Check("a Teams turn appends to the local Pi session", strings.Contains(body, answerFor(token)), "new answer in original session", path)
	checkImportedOnce(s, work.ID, "Plan the alpha release", "Three risks remain")
	for _, chat := range s.Graph.Chats() {
		if chat.ID == work.ID {
			s.Check("the imported chat keeps the local session title", chat.Topic == "💬 e2ehost - Plan the alpha release",
				"💬 e2ehost - Plan the alpha release", chat.Topic)
		}
	}
	modelCount(s, 1)
}

type localSession struct {
	id, path string
}

// The Pi v3 JSONL prefix represents turns finished before daemon startup.
func seedLocalSession(s *scenario, index int, cwd string, start time.Time, texts ...string) localSession {
	s.T.Helper()
	return seedLocalSessionWithProgress(s, index, cwd, start, "", texts...)
}

func seedLocalSessionWithProgress(s *scenario, index int, cwd string, start time.Time, progress string, texts ...string) localSession {
	s.T.Helper()
	local, records := createLocalSession(s, index, cwd, start, progress, texts...)
	s.TrackHistory(local.path, records...)
	return local
}

func createLocalSession(s *scenario, index int, cwd string, start time.Time, progress string, texts ...string) (localSession, []harness.HistoryRecord) {
	s.T.Helper()
	if (len(texts) == 0 && progress != "") || len(texts)%2 != 0 || len(texts) > maxFixtureMessages {
		s.T.Fatalf("invalid local session fixture message count %d", len(texts))
	}
	id := fmt.Sprintf("e2500000-0000-4000-8000-%012d", index)
	dirName := "--" + strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimPrefix(cwd, "/")) + "--"
	dir := filepath.Join(s.Env.PiHome, "sessions", dirName)
	testOK(s.T, os.MkdirAll(dir, 0o700))
	path := filepath.Join(dir, start.Format("2006-01-02T15-04-05.000Z")+"_"+id+".jsonl")
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	testOK(s.T, encoder.Encode(map[string]any{"type": "session", "version": 3, "id": id, "timestamp": start, "cwd": cwd}))
	parent := ""
	var records []harness.HistoryRecord
	for i, text := range texts {
		if i == 1 && progress != "" {
			at := start.Add(time.Second)
			record, _ := seedLocalMessage(at, "00000002", parent, progress, 1)
			record["message"].(map[string]any)["stopReason"] = "toolUse"
			testOK(s.T, encoder.Encode(record))
			records = append(records, harness.HistoryRecord{At: at, Kind: "commentary", Text: progress})
			parent = "00000002"
		}
		at := start.Add(time.Duration(i) * time.Second)
		entryID := fmt.Sprintf("%08x", len(records)+1)
		record, role := seedLocalMessage(at, entryID, parent, text, i)
		testOK(s.T, encoder.Encode(record))
		records = append(records, harness.HistoryRecord{At: at, Kind: role, Text: text})
		parent = entryID
	}
	testOK(s.T, os.WriteFile(path, body.Bytes(), 0o600))
	testOK(s.T, os.Chtimes(path, start, start.Add(time.Hour)))
	return localSession{id: id, path: path}, records
}

func seedLocalMessage(at time.Time, id, parent, text string, index int) (map[string]any, string) {
	content := []map[string]string{{"type": "text", "text": text}}
	role := "user"
	msg := map[string]any{"content": content, "timestamp": at.UnixMilli()}
	if index%2 == 1 {
		role = "assistant"
		msg["api"], msg["provider"], msg["model"], msg["stopReason"] = "openai-completions", "fake", "probe", "stop"
		msg["usage"] = map[string]any{"input": 1, "output": 1, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 2,
			"cost": map[string]int{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0}}
	}
	var parentID any
	if parent != "" {
		parentID = parent
	}
	msg["role"] = role
	return map[string]any{"type": "message", "id": id, "parentId": parentID, "timestamp": at, "message": msg}, role
}
