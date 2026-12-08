package scenarios

import (
	"encoding/json"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// ReadyControlChat and NewWorkChat retain the cxp steps' read barriers so
// user messages arrive after initial cursor discovery.
func readyControlChat(s *scenario) fakegraph.ChatInfo {
	s.T.Helper()
	control := s.WaitControlChat(startupLimit)
	if _, ok := s.WaitSUTMessage(control.ID, "control chat is ready", startupLimit); !ok {
		s.T.FailNow()
	}
	pollAfter(s, control.ID)
	return control
}

func newWorkChat(s *scenario, control fakegraph.ChatInfo, name string) (fakegraph.ChatInfo, string) {
	s.T.Helper()
	dir := s.Env.WorkDir(s.T, name)
	before := knownChats(s)
	post(s, control.ID, "new "+dir)
	work := waitNewWorkChat(s, before, "work chat created for "+name)
	awaitMessage(s, work.ID, "Work chat is ready")
	pollAfter(s, work.ID)
	s.Note("work chat %q for %s", work.Topic, filepath.Base(dir))
	return work, dir
}

func knownChats(s *scenario) map[string]bool {
	before := map[string]bool{}
	for _, c := range s.Graph.Chats() {
		before[c.ID] = true
	}
	return before
}

func waitNewWorkChat(s *scenario, before map[string]bool, label string) fakegraph.ChatInfo {
	s.T.Helper()
	var work fakegraph.ChatInfo
	s.Require(label, commandLimit, func() (bool, string) {
		for _, c := range s.Graph.Chats() {
			if !before[c.ID] && !strings.Contains(c.Topic, harness.ControlChatTopicMarker) {
				work = c
				return true, ""
			}
		}
		return false, fmt.Sprintf("%d chats", len(s.Graph.Chats()))
	})
	return work
}

func pollAfter(s *scenario, chat string) {
	s.T.Helper()
	if _, ok := s.WaitPolled(chat, s.Graph.LastSeq(), commandLimit); !ok {
		s.T.FailNow()
	}
}

func promptConfirmations(s *scenario, chatID, sub string) []fakegraph.Message {
	var out []fakegraph.Message
	for _, m := range s.Graph.Messages(chatID) {
		editedPrompt := m.Origin == fakegraph.OriginUser && strings.Contains(m.Content, "<hr") && strings.Contains(m.PlainText(), "🔧 Helper:")
		if m.Origin != fakegraph.OriginSUT && !editedPrompt {
			continue
		}
		if strings.Contains(harness.NormalizeSpace(m.PlainText()), harness.NormalizeSpace(sub)) {
			out = append(out, m)
		}
	}
	return out
}

func answerFor(token string) string { return "E2EANSWER-1 answer for " + token }

func answerPrompt(s *scenario, chat, prompt, token string) {
	s.T.Helper()
	answer := answerFor(token)
	seq := len(s.Model.RequestTimes()) + 1
	enqueue(s, fakemodel.Text(answer))
	post(s, chat, prompt)
	checkModelPrompt(s, seq, token)
	awaitMessage(s, chat, answer)
}

func awaitQueuedPrompt(s *scenario, chat, prompt string) {
	s.T.Helper()
	if !waitPromptConfirmation(s, chat, prompt, commandLimit) {
		s.T.Fatalf("no confirmation for queued prompt %q", prompt)
	}
}

func waitPromptConfirmation(s *scenario, chat, sub string, timeout time.Duration) bool {
	s.T.Helper()
	return s.WaitFor("prompt confirmation containing "+sub, timeout, func() (bool, string) {
		return len(promptConfirmations(s, chat, sub)) > 0, "confirmation pending"
	})
}

func answerPostMatcher(token string) func(fakegraph.Request) bool {
	return func(r fakegraph.Request) bool {
		return strings.Contains(r.Body, "E2EANSWER") && strings.Contains(r.Body, token)
	}
}

func answerPosts(s *scenario, chat, token string) []fakegraph.Request {
	var out []fakegraph.Request
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Method: "POST", ChatID: chat}) {
		if answerPostMatcher(token)(r) {
			out = append(out, r)
		}
	}
	return out
}

func replyAfter(s *scenario, chat string, seq int64, sub string, timeout time.Duration) (string, bool) {
	s.T.Helper()
	var got string
	ok := s.WaitFor(fmt.Sprintf("reply containing %q", sub), timeout, func() (bool, string) {
		var last string
		for _, m := range s.SUTMessages(chat) {
			if m.RequestSeq <= seq {
				continue
			}
			last = m.PlainText()
			if strings.Contains(strings.ToLower(html.UnescapeString(harness.NormalizeSpace(last))), strings.ToLower(harness.NormalizeSpace(sub))) {
				got = last
				return true, ""
			}
		}
		return false, "last reply: " + clip(last, 160)
	})
	return got, ok
}

func command(s *scenario, chat, text, sub string) (string, bool) {
	s.T.Helper()
	seq := s.Graph.LastSeq()
	post(s, chat, text)
	return replyAfter(s, chat, seq, sub, commandLimit)
}

func clip(s string, n int) string {
	s = harness.NormalizeSpace(s)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func sessionID(s *scenario, chat string) string {
	pattern := regexp.MustCompile(`(?:Work chat created|Local Pi chat detected): (s\d+)`)
	for _, m := range s.SUTMessages(chat) {
		if match := pattern.FindStringSubmatch(m.PlainText()); match != nil {
			return match[1]
		}
	}
	return ""
}

func awaitMessage(s *scenario, chat, text string) {
	s.T.Helper()
	if _, ok := s.WaitSUTMessage(chat, text, commandLimit); !ok {
		s.T.FailNow()
	}
}

func modelPrompt(s *scenario, req fakemodel.Request) string {
	s.T.Helper()
	var body struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	testOK(s.T, json.Unmarshal([]byte(req.Body), &body))
	for i := len(body.Messages) - 1; i >= 0; i-- {
		if msg := body.Messages[i]; msg.Role == "user" {
			return promptText(s, msg.Content)
		}
	}
	s.T.Fatal("Pi model request contains no user message")
	return ""
}

func promptText(s *scenario, data []byte) string {
	s.T.Helper()
	var text string
	if json.Unmarshal(data, &text) == nil {
		return text
	}
	var blocks []struct{ Type, Text string }
	testOK(s.T, json.Unmarshal(data, &blocks))
	var out strings.Builder
	for _, block := range blocks {
		if block.Type == "text" {
			out.WriteString(block.Text)
		}
	}
	return out.String()
}

func checkModelPrompt(s *scenario, seq int, want string) {
	s.T.Helper()
	req := modelRequest(s, seq)
	got := modelPrompt(s, req)
	s.Check("Pi request contains "+want, req.Path == "/v1/chat/completions" && strings.Contains(got, want), want, clip(got, 400))
}

func checkModelProfile(s *scenario, seq int, model, effort string) {
	s.T.Helper()
	var body struct {
		Model  string `json:"model"`
		Effort string `json:"reasoning_effort"`
	}
	testOK(s.T, json.Unmarshal([]byte(modelRequest(s, seq).Body), &body))
	s.Check("Pi request model and reasoning effort", body.Model == model && body.Effort == effort,
		model+"/"+effort, body.Model+"/"+body.Effort)
}

func countPrompts(s *scenario, token string) int {
	count := 0
	for seq := range len(s.Model.RequestTimes()) {
		if strings.Contains(modelPrompt(s, modelRequest(s, seq+1)), token) {
			count++
		}
	}
	return count
}

func modelCount(s *scenario, count int) {
	s.expectedCalls = count
}
