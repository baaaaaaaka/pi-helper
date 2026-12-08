package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp edits/titles_test.go
func TestRenames(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-RENAME", harness.Options{
		Guarantees: []string{"F-CTL-1", "F-CTL-8", "UX:A3"},
		Title:      "control title 🏠; `rename <title>`; `rename hostname <name>` across all chats with a partial failure reported; kept over a restart",
		Budget:     150 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	want := "🏠 Pi Control - " + harness.MachineLabel
	s.Check("the control chat title has 🏠 and the machine", topic(s, control.ID) == want, fmt.Sprintf("%q", want), fmt.Sprintf("%q", topic(s, control.ID)))

	_, ok := command(s, control.ID, "rename", "usage: helper rename <title> or rename <title>")
	s.Check("`rename` without a title shows its usage", ok, "usage", fmt.Sprint(ok))
	reply, ok := command(s, control.ID, "rename Ops desk", "Control chat renamed.")
	want = "🏠 Pi Control - " + harness.MachineLabel + " - Ops desk"
	s.Check("`rename <title>` adds the user title", ok && topic(s, control.ID) == want && strings.Contains(harness.NormalizeSpace(reply), want),
		fmt.Sprintf("%q", want), fmt.Sprintf("title %q; reply %q", topic(s, control.ID), clip(reply, 160)))

	a, _ := newWorkChat(s, control, "host-a")
	b, _ := newWorkChat(s, control, "host-b")
	tok := s.Token("a")
	answerPrompt(s, a.ID, "Tidy the build "+tok, tok)
	awaitMessage(s, control.ID, tok)
	autoA := "💬 " + harness.MachineLabel + " - Tidy the build " + tok
	waitTopic(s, a.ID, autoA, commandLimit)
	topicB := topic(s, b.ID)

	fault := s.Graph.AddFault(fakegraph.Fault{Name: "rename-b", Kind: fakegraph.FaultStatus, Method: "PATCH", Route: "PATCH /chats/{chat}",
		ChatID: b.ID, Status: 403})
	reply, ok = command(s, a.ID, "helper rename hostname newbox", "Hostname renamed.")
	fault.Disarm()
	idB := sessionID(s, b.ID)
	norm := harness.NormalizeSpace(reply)
	s.Check("`rename hostname` reports the renamed chats and the one it could not rename", ok &&
		strings.Contains(norm, "New hostname: newbox") && strings.Contains(norm, "Control chat: updated") &&
		strings.Contains(norm, "Work chats: 1 updated") && strings.Contains(norm, "Some chat titles were not updated:") &&
		strings.Contains(norm, idB+": "), "control updated, 1 work chat, "+idB+" listed as not updated", fmt.Sprintf("%q", clip(reply, 400)))
	wantCtl := "🏠 Pi Control - newbox - Ops desk"
	wantA := "💬 newbox - Tidy the build " + tok
	s.Check("the machine is renamed in every title, without nesting", topic(s, control.ID) == wantCtl && topic(s, a.ID) == wantA && topic(s, b.ID) == topicB,
		fmt.Sprintf("%q, %q, B unchanged", wantCtl, wantA), fmt.Sprintf("%q, %q, %q", topic(s, control.ID), topic(s, a.ID), topic(s, b.ID)))

	s.StopSUT()
	from := s.Graph.LastSeq()
	s.StartSUT()
	status, ok := command(s, control.ID, "status", "newbox")
	after := s.Token("after")
	answerPrompt(s, a.ID, "And the tests "+after, after)
	awaitMessage(s, control.ID, after)
	pollAfter(s, control.ID)
	s.Check("the new hostname outlives a restart", ok && topic(s, control.ID) == wantCtl && len(s.Graph.Requests(fakegraph.RequestFilter{ChatID: control.ID, Method: "PATCH", Route: "PATCH /chats/{chat}", Since: from})) == 0,
		"status names newbox; control title kept", fmt.Sprintf("status %q; title %q; %d renames", clip(status, 160), topic(s, control.ID), len(s.Graph.Requests(fakegraph.RequestFilter{ChatID: control.ID, Method: "PATCH", Route: "PATCH /chats/{chat}", Since: from}))))
}
func topic(s *scenario, chatID string) string {
	chat, _ := s.Graph.Chat(chatID)
	return chat.Topic
}

func waitTopic(s *scenario, chatID, expected string, timeout time.Duration) bool {
	return s.WaitFor("chat title "+expected, timeout, func() (bool, string) {
		got := topic(s, chatID)
		return got == expected, got
	})
}
