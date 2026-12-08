package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp dashboard/cli_chat_test.go
func TestControlRecreateCLI(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "dashboard", "CONTROL-RECREATE", harness.Options{
		Guarantees: []string{"F-CTL-2"},
		Title:      "`cxp teams control --recreate --yes`: a fresh control chat, the old one gets an @mentioned link and is no longer served",
		Budget:     120 * time.Second,
	})
	old := readyControlChat(s)
	recreateRefused(s, "rerun with --yes", "teams", "control", "--recreate")
	s.Check("refusal creates no chat", len(s.Graph.Chats()) == 1, "one control chat", fmt.Sprint(s.Graph.Chats()))
	before, since := knownChats(s), s.Graph.LastSeq()
	fresh := runRecreate(s, before, old.ID, "Teams control chat recreated:", "teams", "control", "--recreate", "--yes")
	ready := "control chat is ready."
	awaitMessage(s, fresh.ID, ready)
	assertMoveNotice(s, old.ID, fresh.ID, since, "Open the new Control chat:")
	news := s.SUTMessages(fresh.ID)
	s.Check("the moved link precedes the new chat notice and ready anchor",
		len(news) == 2 && strings.Contains(news[0].PlainText(), "Control chat recreated.") && len(news[0].Mentions) == 1 &&
			strings.Contains(news[1].PlainText(), ready) && countIn(s, old.ID, "This chat moved") == 1,
		"one @mentioned notice followed by the ready anchor", fmt.Sprint(s.Transcript(fresh.ID, 4)))
	expectCommand(s, fresh.ID, "help", "Use this chat to choose a workspace")
	newWorkChat(s, fresh, "after-recreate")
	checkRetiredChat(s, old.ID, fresh.ID, "help")
}

// cxp dashboard/cli_chat_test.go
func TestWorkChatRecreateCLI(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "dashboard", "WORK-RECREATE", harness.Options{
		Guarantees: []string{"F-WRK-9"},
		Title:      "`cxp teams chat recreate s001 --history full --yes`: a fresh work chat with the whole history, then the recreated notice; the session continues there",
		Budget:     150 * time.Second,
		NoStart:    true,
	})
	modelCount(s, 2)
	dir := s.Env.WorkDir(t, "recreate")
	local := seedLocalSession(s, 1, dir, dashboardFixtureTime(), "Plan the cache", "Cache planned", "Add eviction", "Eviction added")
	s.StartSUT()
	control := readyControlChat(s)
	before := knownChats(s)
	post(s, control.ID, "continue "+local.id)
	old := waitNewWorkChat(s, before, "s001")
	awaitMessage(s, old.ID, "Import complete")
	first := s.Token("first")
	answerPrompt(s, old.ID, "Please answer "+first, first)
	awaitMessage(s, control.ID, first)
	recreateRefused(s, "rerun with --yes", "teams", "chat", "recreate", "s001")
	recreateRefused(s, "expected none or full", "teams", "chat", "recreate", "s001", "--history", "some", "--yes")
	recreateRefused(s, "Teams session not found", "teams", "chat", "recreate", "s999", "--yes")
	s.Check("refusals create no chat", len(s.Graph.Chats()) == 2, "two chats", fmt.Sprint(s.Graph.Chats()))
	fresh := recreateWorkWithHistory(s, old.ID, first)
	next := s.Token("second")
	answerPrompt(s, fresh.ID, "Please answer "+next, next)
	req := modelRequest(s, 2)
	s.Check("the moved chat keeps the same thread history", strings.Contains(req.Body, first), first, clip(req.Body, 600))
	checkRetiredChat(s, old.ID, fresh.ID, "Please answer "+s.Token("old"))
}

func recreateWorkWithHistory(s *scenario, old, first string) fakegraph.ChatInfo {
	before, since := knownChats(s), s.Graph.LastSeq()
	fresh := runRecreate(s, before, old, "Teams work chat recreated:",
		"teams", "chat", "recreate", "s001", "--history", "full", "--yes")
	awaitMessage(s, fresh.ID, "Work chat is ready.")
	assertMoveNotice(s, old, fresh.ID, since, "Open the new Work chat for s001:")
	for _, text := range []string{"Cache planned", "Add eviction", "Eviction added", answerFor(first),
		"Import complete",
		"Full local Pi history is now up to date in this chat.", "Work chat recreated: s001.", "Work chat is ready."} {
		n := countIn(s, fresh.ID, text)
		s.Check("new work chat includes "+text, n == 1, "one occurrence", fmt.Sprint(n))
	}
	for _, text := range []string{"Session: Plan the cache", "Plan the cache", "Please answer " + first} {
		n := 0
		for _, msg := range s.SUTMessages(fresh.ID) {
			if strings.Contains(msg.Content, "<p>"+text+"</p>") {
				n++
			}
		}
		s.Check("new work chat includes "+text, n == 1, "one paragraph", fmt.Sprint(n))
	}
	order := []string{"Eviction added", "Work chat recreated: s001.", "Work chat is ready."}
	at := 0
	for _, msg := range s.SUTMessages(fresh.ID) {
		if at < len(order) && strings.Contains(msg.PlainText(), order[at]) {
			at++
		}
	}
	s.Check("new work chat posts history, notice, then ready anchor", at == len(order),
		strings.Join(order, ", "), fmt.Sprint(s.Transcript(fresh.ID, 12)))
	return fresh
}

func recreateRefused(s *scenario, want string, args ...string) {
	out, code := s.RunCLI(commandLimit, args...)
	s.Check("refuses "+strings.Join(args, " "), code != 0 && strings.Contains(out, want),
		want, fmt.Sprintf("exit %d: %s", code, out))
}

func runRecreate(s *scenario, before map[string]bool, previous, announcement string, args ...string) fakegraph.ChatInfo {
	result := s.RunCLIAs(commandLimit, harness.CLIAs{}, args...)
	if result.Code != 0 {
		s.T.Fatalf("pih %s: exit %d: %s", strings.Join(args, " "), result.Code, result.Combined)
	}
	for _, chat := range s.Graph.Chats() {
		if !before[chat.ID] {
			want := []string{announcement, "Chat ID: " + chat.ID, "Previous Chat ID: " + previous}
			for _, text := range want {
				s.Check("recreate output includes "+text, strings.Contains(result.Stdout, text), text, result.Stdout)
			}
			s.Check("maintenance CLI does not call Graph directly",
				len(s.Graph.Requests(fakegraph.RequestFilter{Instance: "pih-cli"})) == 0, "no CLI requests", result.Stdout)
			return chat
		}
	}
	s.T.Fatalf("recreate succeeded without creating a new chat: %s", result.Stdout)
	return fakegraph.ChatInfo{}
}

func assertMoveNotice(s *scenario, old, fresh string, since int64, label string) {
	notices := s.SUTMessagesContaining(old, "This chat moved")
	if len(notices) != 1 {
		s.T.Errorf("move notices in %s: got %d, want one", old, len(notices))
		return
	}
	moved := notices[0]
	s.Check("old chat gets one @mentioned link", moved.RequestSeq > since && len(moved.Mentions) == 1 &&
		containsTeamsChatLink(moved.Content, fresh) && strings.Contains(moved.PlainText(), label), label, moved.PlainText())
	if messages := s.SUTMessages(fresh); len(messages) > 0 {
		s.Check("old chat link is posted first", moved.RequestSeq < messages[0].RequestSeq,
			"moved link before announcement", fmt.Sprintf("%d vs %d", moved.RequestSeq, messages[0].RequestSeq))
	}
}

func checkRetiredChat(s *scenario, old, fresh, prompt string) {
	since := s.Graph.LastSeq()
	post(s, old, prompt)
	pollAfter(s, fresh)
	for _, msg := range s.SUTMessages(old) {
		if msg.RequestSeq > since {
			s.T.Errorf("retired chat received a reply: %s", msg.PlainText())
		}
	}
}
