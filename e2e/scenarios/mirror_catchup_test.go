package scenarios

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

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
