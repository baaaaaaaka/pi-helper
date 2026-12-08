package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
)

// cxp edits/titles_test.go
func TestWorkChatTitle(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-TITLE", harness.Options{
		Guarantees: []string{"F-WRK-2"},
		Title:      "a work chat's title follows its first prompt, then the Codex thread name; `helper rename` fixes it",
		Budget:     120 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "title")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Fix the login bug "+first, first)
	awaitMessage(s, control.ID, first)
	expectWorkTopic(s, work.ID, "Fix the login bug "+first)
	terminal := attachTerminal(s, onePiSession(s))
	setTerminalTitle(s, terminal, "Login bug triage")
	second := s.Token("second")
	answerPrompt(s, work.ID, "Keep going "+second, second)
	awaitMessage(s, control.ID, second)
	expectWorkTopic(s, work.ID, "Login bug triage")

	reply := expectCommand(s, work.ID, "helper rename Release prep", "Work chat renamed.")
	want := expectWorkTopic(s, work.ID, "Release prep")
	s.Check("the rename reply names the new title", strings.Contains(harness.NormalizeSpace(reply), want), want, reply)
	from := s.Graph.LastSeq()
	setTerminalTitle(s, terminal, "Something else")
	third := s.Token("third")
	answerPrompt(s, work.ID, "One more thing "+third, third)
	awaitMessage(s, control.ID, third)
	pollAfter(s, work.ID)
	renames := s.Graph.Requests(fakegraph.RequestFilter{Route: "PATCH /chats/{chat}", ChatID: work.ID, Since: from})
	s.Check("a manually assigned title stays pinned", topic(s, work.ID) == want && len(renames) == 0,
		want+", no rename", fmt.Sprintf("%q; %d renames", topic(s, work.ID), len(renames)))
	expectCommand(s, work.ID, "helper rename", "usage: helper rename <title>")
}

func setTerminalTitle(s *scenario, terminal *scenarioTerminal, title string) {
	terminal.input(s, "/name "+title+"\r")
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), "Session name set: "+title)
	})
}

func expectWorkTopic(s *scenario, chat, name string) string {
	want := "💬 " + harness.MachineLabel + " - " + name
	waitTopic(s, chat, want, commandLimit)
	return want
}
