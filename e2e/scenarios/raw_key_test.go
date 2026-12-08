package scenarios

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp chats/prompt_input_test.go
func TestRawAPIKeyRefused(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "R-26", harness.Options{
		Guarantees: []string{"R-26"},
		Title:      "a raw API key typed in a work or control chat is refused (v0.1.20's first sentence), runs nothing and is stored redacted",
		Budget:     60 * time.Second,
	})
	modelCount(s, 1)
	const refusal = "I cannot accept raw API keys in normal Teams messages."
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "keys")
	key := "sk-" + strings.ToLower(strings.ReplaceAll(s.Token("KEYCANARY"), "-", "")) + "0123456789abcdef"
	tok := s.Token("withkey")
	from := s.Graph.LastSeq()
	post(s, work.ID, "Use this key for the deploy script: "+key+" "+tok)
	_, refused := s.WaitSUTMessage(work.ID, refusal, commandLimit)
	from2 := s.Graph.LastSeq()
	post(s, control.ID, "helper status --api-key "+key)
	_, refusedControl := s.WaitSUTMessage(control.ID, refusal, commandLimit)
	pollAfter(s, work.ID)
	until := s.Graph.LastSeq()
	after := s.Token("after")
	answerPrompt(s, work.ID, "Now a normal request "+after, after)
	awaitMessage(s, control.ID, after)
	pollAfter(s, work.ID)

	var replies, controlReplies []string
	quoted := 0
	for _, m := range s.SUTMessages(work.ID) {
		if m.RequestSeq > from && m.RequestSeq <= until {
			replies = append(replies, harness.NormalizeSpace(m.PlainText()))
			quoted += len(m.QuotedIDs)
		}
	}
	for _, m := range s.SUTMessages(control.ID) {
		if m.RequestSeq > from2 && m.RequestSeq <= until {
			controlReplies = append(controlReplies, harness.NormalizeSpace(m.PlainText()))
			quoted += len(m.QuotedIDs)
		}
	}
	s.Check("R-26 a key in a work chat is refused with nothing else", refused && len(replies) == 1, "1 refusal", fmt.Sprintf("%q", replies), s.Transcript(work.ID, 8)...)
	s.Check("R-26 a key in the control chat is refused and the command does not run", refusedControl && len(controlReplies) == 1,
		"1 refusal, no status", fmt.Sprintf("%q", controlReplies))
	s.Check("R-26 the message never reaches Codex", countPrompts(s, tok) == 0, "0 turns", fmt.Sprint(countPrompts(s, tok)))
	s.Check("R-26 the refusal does not quote the message", quoted == 0, "no quote", fmt.Sprint(quoted))
	assertKeyStaysPrivate(s, work.ID, control.ID, key)
}

func assertKeyStaysPrivate(s *scenario, work, control, key string) {
	var where []string
	store := entryStore(s)
	for _, p := range []string{store, store + "-wal"} {
		data, err := os.ReadFile(p)
		if err != nil && (p == store || !os.IsNotExist(err)) {
			testOK(s.T, err)
		}
		if bytes.Contains(data, []byte(key)) {
			where = append(where, filepath.Base(p))
		}
	}
	if strings.Contains(s.OutputTail(1<<20), key) {
		where = append(where, "helper output")
	}
	for _, m := range append(s.SUTMessages(work), s.SUTMessages(control)...) {
		if strings.Contains(m.Content, key) {
			where = append(where, "posted message")
		}
	}
	// No Graph write of the helper carries the key either (an edit of the
	// owner's message, such as the user label, would send it back).
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{}) {
		if r.Method != "GET" && strings.Contains(r.Body, key) {
			where = append(where, r.Route)
		}
	}
	s.Check("R-26 the key is not stored, logged or posted", len(where) == 0, "nowhere", fmt.Sprint(where))
}
