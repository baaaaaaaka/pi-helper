package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp dashboard/order_test.go
func inOrder(text string, parts ...string) bool {
	at := 0
	for _, p := range parts {
		i := strings.Index(text[at:], p)
		if i < 0 {
			return false
		}
		at += i + len(p)
	}
	return true
}

func TestChatListsMostRecentLast(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "dashboard", "DASH-ORDER", harness.Options{
		Guarantees: []string{"dash-order"},
		Title:      "`st`, `list` and `stats` list the chats by Codex activity, the most recent last; Teams-only activity does not count",
		Budget:     4 * time.Minute,
		NoStart:    true,
	})
	modelCount(s, 2)
	old := seedLocalSession(s, 1, s.Env.WorkDir(t, "imported"), time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC), "Plan the old release", "Old release planned")
	s.StartSUT()
	control := readyControlChat(s)
	alpha, _ := newWorkChat(s, control, "alpha") // s001
	beta, _ := newWorkChat(s, control, "beta")   // s002
	ask := func(chatID, label string) {
		token := s.Token(label)
		testOK(t, s.Model.Enqueue(fakemodel.Reply{
			Steps:     []fakemodel.Step{fakemodel.Text(answerFor(token))},
			ChatUsage: fakemodel.ChatUsage{Input: 1200, Output: 80},
		}))
		post(s, chatID, "Please answer "+token)
		_, ok := s.WaitSUTMessage(chatID, answerFor(token), commandLimit)
		s.Check("the "+label+" turn is answered", ok && countPrompts(s, token) == 1, "answered", strings.Join(s.Transcript(chatID, 4), " | "))
		// The control chat's "Codex finished" alert follows the answer;
		// wait for it so the control chat's transcript has one order.
		_, alerted := s.WaitSUTMessage(control.ID, "Request: Please answer "+token, commandLimit)
		s.Check("the "+label+" alert is in the control chat", alerted, "Codex finished alert", strings.Join(s.Transcript(control.ID, 4), " | "))
	}
	ask(beta.ID, "beta")
	ask(alpha.ID, "alpha")
	before := knownChats(s)
	post(s, control.ID, "continue "+old.id) // s003, local history from January
	imported := waitNewWorkChat(s, before, "the imported session's work chat")
	_, done := s.WaitSUTMessage(imported.ID, "Import complete", commandLimit)
	s.Check("the old session is imported", done, "Import complete", strings.Join(s.Transcript(imported.ID, 4), " | "))
	newWorkChat(s, control, "gamma") // s004: no Codex history yet
	command(s, beta.ID, "helper model", "Selection:")
	pollAfter(s, control.ID)

	want := []string{"s003", "s002", "s001", "s004"}
	st := expectCommand(s, control.ID, "st", "Active Work chats")
	var sessions []string
	for _, l := range want {
		sessions = append(sessions, "Session: "+l)
	}
	s.Check("`st` lists the chats by Codex activity, the most recent last", inOrder(st, sessions...),
		strings.Join(want, ", "), clip(st, 1200))
	list := expectCommand(s, control.ID, "list", "Sessions:")
	var rows []string
	for _, l := range want {
		rows = append(rows, l+" —")
	}
	s.Check("`list` uses the same order", inOrder(list, rows...), strings.Join(want, ", "), clip(list, 600))
	post(s, control.ID, "stats")
	stats, ok := s.WaitSUTMessage(control.ID, "Scope: all Work chats", commandLimit)
	if !ok {
		t.Fatal("missing Control stats reply")
	}
	s.Check("`stats` lists the chats with usage in the same order",
		inOrder(stats.Content, "<tr><td>s003</td>", "<tr><td>s002</td>", "<tr><td>s001</td>"),
		"s003, then s002, then s001", fmt.Sprint(clip(stats.Content, 1200)))
}
