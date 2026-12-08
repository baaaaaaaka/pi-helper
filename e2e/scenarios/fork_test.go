package scenarios

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const (
	forkHistoryMarker = "History import complete. The new Pi chat is ready."
	forkHistoryLimit  = 2 * time.Minute
)

// cxp commands/commands_test.go
func TestWorkForkCreatesNewSession(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-FORK", harness.Options{
		Guarantees: []string{"F-WRK-10", "R-41"},
		Title:      "`new` creates a session; `helper fork` copies it into a new chat on a forked thread",
		Budget:     100 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	parent, _ := newWorkChat(s, control, "fork")
	first := forkAsk(s, control.ID, parent.ID, "before")
	child := requestFork(s, parent.ID, "helper fork")
	verifyForkHistory(s, child.ID, parent.ID, control.ID, "Please answer "+first, answerFor(first))
	inChild := forkAsk(s, control.ID, child.ID, "infork")
	after := forkAsk(s, control.ID, parent.ID, "after")
	checkForkIsolation(s, first, inChild, after)
}

// cxp commands/fork_history_test.go
func TestControlForkHistory(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "FORK-CTL", harness.Options{
		Guarantees: []string{"F-CTL-13", "F-WRK-10"},
		Title:      "control `fork <session>`: the fork chat gets the history, then the marker; the link follows in the parent",
		Budget:     120 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	parent, _ := newWorkChat(s, control, "forkctl")
	first := forkAsk(s, control.ID, parent.ID, "one")
	second := forkAsk(s, control.ID, parent.ID, "two")
	child := requestFork(s, control.ID, "fork s001")
	verifyForkHistory(s, child.ID, parent.ID, control.ID, "Please answer "+first, answerFor(first), "Please answer "+second, answerFor(second))
	inChild := forkAsk(s, control.ID, child.ID, "infork")
	s.Check("the fork uses the copied history", strings.Contains(modelRequest(s, 3).Body, answerFor(second)), answerFor(second), clip(modelRequest(s, 3).Body, 600))
	s.Check("only the fork gets its new answer", countIn(s, child.ID, answerFor(inChild)) == 1 &&
		countIn(s, parent.ID, answerFor(inChild)) == 0, "1 answer in child", fmt.Sprint(s.Transcript(child.ID, 8)))
	s.Check("the completion link stays out of the Control chat", countIn(s, control.ID, "Fork complete") == 0, "no link", fmt.Sprint(s.Transcript(control.ID, 8)))
}

// cxp commands/fork_running_test.go
func TestForkWhileRunning(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "FORK-RUNNING", harness.Options{
		Guarantees: []string{"F-WRK-10", "F-CTL-13", "R-41"},
		Title:      "`helper fork` while a turn runs: requested, then one completion with the link; the running turn stays in the original",
		Budget:     120 * time.Second,
	})
	modelCount(s, 3)
	running := s.Token("running")
	control := readyControlChat(s)
	parent, _ := newWorkChat(s, control, "forkrun")
	first := forkAsk(s, control.ID, parent.ID, "before")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text(answerFor(running)))
	post(s, parent.ID, "Long job "+running)
	awaitBarrier(s, gate)
	checkModelPrompt(s, 2, running)
	child := requestFork(s, parent.ID, "helper fork")
	verifyForkHistory(s, child.ID, parent.ID, control.ID, "Please answer "+first, answerFor(first))
	forkAsk(s, control.ID, child.ID, "infork")
	req := modelRequest(s, 3)
	s.Check("the child has the completed turn without the running prompt", strings.Contains(req.Body, answerFor(first)) &&
		!strings.Contains(req.Body, running), "completed history only", clip(req.Body, 700))
	gate.Release()
	awaitMessage(s, parent.ID, answerFor(running))
	awaitMessage(s, control.ID, running)
	s.Check("running turn finishes once and stays in the parent", countIn(s, parent.ID, answerFor(running)) == 1 &&
		countIn(s, child.ID, running) == 0 && countPrompts(s, running) == 1,
		"one call, one parent answer", fmt.Sprint(s.Transcript(parent.ID, 8)))
}

// cxp commands/fork_history_test.go
func TestForkHistorySurvivesACrash(t *testing.T) {
	harness.Parallel(t)
	const turns = 40
	s := newScenario(t, "commands", "FORK-CRASH", harness.Options{
		Guarantees: []string{"F-WRK-10", "R-41", "R-2"},
		Title:      "kill -9 in the middle of a fork's history; after the restart every record is posted exactly once, then the marker, then the link",
		Budget:     5 * time.Minute,
		Interval:   time.Second,
		NoStart:    true,
	})
	dir := s.Env.WorkDir(t, "longfork")
	records := make([]string, 0, 2*turns)
	for i := 1; i <= turns; i++ {
		records = append(records, fmt.Sprintf("Forked session prompt number %02d", i), fmt.Sprintf("Forked session answer number %02d", i))
	}
	seed := seedLocalSession(s, 1, dir, dashboardFixtureTime(), records...)
	s.StartSUT()
	control := readyControlChat(s)
	before := knownChats(s)
	post(s, control.ID, "continue "+seed.id)
	parent := waitNewWorkChat(s, before, "parent for the long fork")
	awaitForkMessage(s, parent.ID, "Import complete")
	hold := s.Graph.AddFault(fakegraph.Fault{Name: "hold fork history", Method: "POST", Times: 1, Kind: fakegraph.FaultAcceptedHold,
		Match: func(r fakegraph.Request) bool {
			return r.ChatID != parent.ID && strings.Contains(r.Body, "Forked session answer number 05")
		}})
	child := requestFork(s, parent.ID, "helper fork")
	s.Require("at least one child history post is accepted but unconfirmed", commandLimit, func() (bool, string) {
		accepted := countIn(s, child.ID, "Forked session answer number 05")
		return hold.Fired() == 1 && accepted == 1, fmt.Sprintf("%d fault matches, %d accepted posts", hold.Fired(), accepted)
	})
	s.Check("crash is before completion", countIn(s, child.ID, forkHistoryMarker) == 0 && countIn(s, parent.ID, "Fork complete") == 0,
		"no marker or link yet", fmt.Sprint(s.Transcript(child.ID, 6)))
	s.CrashSUT()
	s.StartSUT()
	verifyForkHistory(s, child.ID, parent.ID, control.ID, records...)
	if n := countIn(s, control.ID, "Delivery unconfirmed in s002"); n != 0 {
		t.Errorf("accepted fork record produced %d delivery warnings", n)
	}
	onceEach(s, child.ID, "child notice", "Forked from s001")
	onceEach(s, parent.ID, "parent history", records[1])
}

func requestFork(s *scenario, origin, cmd string) fakegraph.ChatInfo {
	s.T.Helper()
	before := knownChats(s)
	expectCommand(s, origin, cmd, "Fork requested", "parent cutoff")
	return waitNewWorkChat(s, before, "fork work chat")
}

func forkAsk(s *scenario, control, chat, label string) string {
	s.T.Helper()
	token := s.Token(label)
	answerPrompt(s, chat, "Please answer "+token, token)
	awaitMessage(s, control, token)
	return token
}

func verifyForkHistory(s *scenario, child, parent, control string, records ...string) {
	s.T.Helper()
	awaitForkMessage(s, child, forkHistoryMarker)
	awaitMessage(s, parent, "Fork complete")
	awaitMessage(s, control, "Work chat created: s002")
	markers := s.SUTMessagesContaining(child, forkHistoryMarker)
	done := s.SUTMessagesContaining(parent, "Fork complete")
	created := s.SUTMessagesContaining(control, "Work chat created: s002")
	if len(markers) != 1 || len(done) != 1 || len(created) != 1 {
		s.T.Errorf("fork marker, link and announcement counts: got %d, %d, %d; want one each", len(markers), len(done), len(created))
		return
	}
	for _, text := range records {
		history := s.SUTMessagesContaining(child, text)
		s.Check("fork posts history once before the marker: "+text, len(history) == 1 && history[0].RequestSeq < markers[0].RequestSeq,
			"one record before marker", fmt.Sprint(len(history)))
	}
	s.Check("fork link and Control announcement follow the marker", markers[0].RequestSeq < done[0].RequestSeq &&
		markers[0].RequestSeq < created[0].RequestSeq && containsTeamsChatLink(done[0].Content, child),
		"marker then link to child and Control announcement", fmt.Sprint(s.Transcript(parent, 6)))
}

func awaitForkMessage(s *scenario, chat, text string) {
	s.T.Helper()
	if _, ok := s.WaitSUTMessage(chat, text, forkHistoryLimit); !ok {
		s.T.Fatalf("missing %q in fork history: %v", text, s.Transcript(chat, 6))
	}
}

func containsTeamsChatLink(body, chat string) bool {
	return strings.Contains(body, "https://teams.microsoft.com/l/chat/"+url.QueryEscape(chat)+"/")
}

func checkForkIsolation(s *scenario, first, child, parent string) {
	childRequest, parentRequest := modelRequest(s, 2), modelRequest(s, 3)
	s.Check("subsequent Pi requests share the fork snapshot but no new turns", strings.Contains(childRequest.Body, answerFor(first)) &&
		strings.Contains(parentRequest.Body, answerFor(first)) && !strings.Contains(childRequest.Body, parent) &&
		!strings.Contains(parentRequest.Body, child), "both inherit pre-fork answer; independent requests", clip(parentRequest.Body, 700))
}
