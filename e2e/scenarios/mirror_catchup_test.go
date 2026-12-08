package scenarios

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp restart/r09_mirror_test.go
func TestR09_R10_MirrorTUIRollout(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "restart", "R-9-10", harness.Options{
		Guarantees: []string{"R-9", "R-10", "R-2", "R-34", "F-MIR-1", "F-MIR-4", "UX:附录A/追平与镜像"},
		Title:      "TUI rollout mirrored once; incremental catch-up after stop; down-time session discovered",
		Budget:     150 * time.Second,
	})
	control := readyControlChat(s)
	start := dashboardFixtureTime()
	seedLocalSession(s, 10, s.Env.WorkDir(t, "watch-probe"), start, "Watcher probe", "Watcher ready")
	waitMirrorAnswer(s, "Watcher ready")
	waitOutboxSettled(s, entryStore(s))
	before := len(s.Graph.Chats())

	p1, a1 := s.Token("tuiprompt1"), s.Token("tuianswer1")
	local := seedLocalSession(s, 11, s.Env.WorkDir(t, "r09-tui-1"), start, "Local question "+p1, "Local answer "+a1)
	chat := waitMirrorAnswer(s, a1)
	s.Check("exactly one work chat was created", len(s.Graph.Chats()) == before+1, "one new chat", fmt.Sprint(len(s.Graph.Chats())-before))
	p2, a2 := s.Token("tuiprompt2"), s.Token("tuianswer2")
	appendLocalTurn(s, local.path, start, 2, "Second local question "+p2, "Second local answer "+a2)
	awaitMessage(s, chat.ID, a2)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()

	p3, a3 := s.Token("tuiprompt3"), s.Token("tuianswer3")
	appendLocalTurn(s, local.path, start, 4, "Third local question "+p3, "Third local answer "+a3)
	p4, a4 := s.Token("downprompt"), s.Token("downanswer")
	seedLocalSession(s, 12, s.Env.WorkDir(t, "r09-tui-down"), start, "Created while helper was down "+p4, "Down answer "+a4)
	s.StartSUT()
	awaitMessage(s, chat.ID, a3)
	down := waitMirrorAnswer(s, a4)
	awaitMessage(s, control.ID, p4)
	s.Check("a session created while down has a different work chat", down.ID != chat.ID, "different chats", down.ID)
	assertLocalTurns(s, chat.ID, []string{"Local question " + p1, a1, "Second local question " + p2, a2, "Third local question " + p3, a3})
}

func waitMirrorAnswer(s *scenario, answer string) fakegraph.ChatInfo {
	s.T.Helper()
	var chat fakegraph.ChatInfo
	s.Require("local answer mirrored: "+answer, commandLimit, func() (bool, string) {
		chats := chatsWithSUTText(s, answer)
		if len(chats) != 1 {
			return false, fmt.Sprintf("%d chats", len(chats))
		}
		chat = chats[0]
		return len(s.SUTMessagesContaining(chat.ID, answer)) == 1, "duplicate answers"
	})
	return chat
}

func appendLocalTurn(s *scenario, path string, start time.Time, index int, prompt, answer string) {
	s.T.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	testOK(s.T, err)
	var history [2]harness.HistoryRecord
	var writeErr error
	for i, text := range [2]string{prompt, answer} {
		at := start.Add(time.Duration(index+i) * time.Second)
		entry, role := seedLocalMessage(at, fmt.Sprintf("%08x", index+i+1), fmt.Sprintf("%08x", index+i), text, index+i)
		history[i] = harness.HistoryRecord{At: at, Kind: role, Text: text}
		if writeErr = json.NewEncoder(file).Encode(entry); writeErr != nil {
			break
		}
	}
	closeErr := file.Close()
	testOK(s.T, writeErr)
	testOK(s.T, closeErr)
	s.TrackHistory(path, history[:]...)
}

func assertLocalTurns(s *scenario, chat string, records []string) {
	s.T.Helper()
	var order []string
	for _, m := range s.SUTMessages(chat) {
		for i, record := range records {
			text := m.PlainText()
			if strings.Contains(text, record) && (i%2 == 1 || strings.Contains(text, "🧑‍💻 User:")) {
				order = append(order, record)
			}
		}
	}
	s.Check("local prompts and answers are mirrored once and in order", strings.Join(order, "\n") == strings.Join(records, "\n"),
		fmt.Sprint(records), fmt.Sprint(order))
}
