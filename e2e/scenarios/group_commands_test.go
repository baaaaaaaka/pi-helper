package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp chats/group_commands_test.go
func TestGroupChatMentionsAndCoworkerCommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "GROUP-CMDS", harness.Options{
		Guarantees: []string{"F-WRK-12", "F-WRK-13", "R-27", "UX:A6"},
		Title:      "group work chat: bare @codex gets the hint; a coworker's `helper`/`!` command is refused (owner only); coworker ACK text; owner commands run",
		Budget:     150 * time.Second,
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "group")
	if err := s.Graph.AddCoworker(work.ID); err != nil {
		t.Fatal(err)
	}
	reply := func(seq int64, sub string) (string, []string, bool) {
		var got string
		var quoted []string
		ok := s.WaitFor(fmt.Sprintf("reply containing %q", sub), commandLimit, func() (bool, string) {
			for _, m := range s.SUTMessages(work.ID) {
				if m.RequestSeq > seq && strings.Contains(m.PlainText(), sub) {
					got, quoted = harness.NormalizeSpace(m.PlainText()), m.QuotedIDs
					return true, ""
				}
			}
			return false, ""
		})
		return got, quoted, ok
	}
	coworker := func(text string) (string, int64) {
		seq := s.Graph.LastSeq()
		m, err := s.Graph.PostAsCoworker(work.ID, text)
		if err != nil {
			t.Fatal(err)
		}
		return m.ID, seq
	}

	checkCoworkerCommands(s, control.ID, work.ID, reply, coworker)
}

func checkCoworkerCommands(s *scenario, controlID, workID string, reply func(int64, string) (string, []string, bool), coworker func(string) (string, int64)) {
	const bare = "Mention received, but there is no Pi request text. Add the task after @pi."
	_, seq := coworker("@pi")
	got, _, ok := reply(seq, "Mention received")
	s.Check("a coworker's bare @pi gets the hint", ok && strings.HasSuffix(got, bare), bare, got)

	const owner = "Only the helper owner can run helper commands in this Work chat. Send a normal question or task here and I will pass it to Pi."
	for _, text := range []string{"@pi helper status", "@pi !status"} {
		id, seq := coworker(text)
		got, quoted, ok := reply(seq, "Only the helper owner")
		s.Check(fmt.Sprintf("a coworker's `%s` is refused, quoting it", text), ok && strings.HasSuffix(got, owner) && len(quoted) == 1 && quoted[0] == id,
			owner+" (quoting the command)", fmt.Sprintf("%s quoted=%v", got, quoted))
	}

	token := s.Token("coworker")
	enqueue(s, fakemodel.Text(answerFor(token)))
	id, seq := coworker("@pi Please answer " + token)
	got, quoted, ok := reply(seq, "Request accepted")
	s.Check("a coworker's request gets the coworker ACK", ok && strings.Contains(got, "⏳ Pi received your question. Request accepted.") && strings.Contains(got, "Received at ") && len(quoted) == 1 && quoted[0] == id,
		"⏳ Pi received your question. Request accepted. (quoting the request)", fmt.Sprintf("%s quoted=%v", got, quoted))
	awaitMessage(s, workID, answerFor(token))
	awaitMessage(s, controlID, token)

	seq = s.Graph.LastSeq()
	post(s, workID, "@pi")
	got, _, ok = reply(seq, "Mention received")
	s.Check("the owner's bare @pi gets the hint", ok && strings.HasSuffix(got, bare), bare, got)
	for _, text := range []string{"@pi !status", "!status"} {
		seq := s.Graph.LastSeq()
		post(s, workID, text)
		got, _, ok := reply(seq, "queued. Directory:")
		s.Check(fmt.Sprintf("the owner's `%s` runs", text), ok, "the work-chat status", got)
	}
	modelCount(s, 1)
}
