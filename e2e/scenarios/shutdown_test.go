package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp sharedhome/shutdown_forms_test.go
func TestShutdownSlashForm(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "SHUTDOWN-FORMS", harness.Options{
		Guarantees: []string{"F-XM-4", "UX:A4", "UX:附录A/服务与运维"},
		Title:      "`/shutdown` in the control chat is `shutdown`: one reply, the helper stops, the message is not labelled",
		Budget:     120 * time.Second,
		Seam:       stopSeam(),
	})
	modelCount(s, 0)
	control := readyControlChat(s)
	from := s.Graph.LastSeq()
	const notice = "Stopped on all machines. Teams is no longer read, so it cannot be restarted from here: run pih teams start on any machine."
	reply := expectCommand(s, control.ID, "/shutdown", "Stopped on all machines")
	s.Check("the shutdown reply names the pih command", reply == "🔧 Helper: "+notice, notice, reply)
	waitTeamsDisabled(s)
	edits := s.Graph.Requests(fakegraph.RequestFilter{Route: "PATCH /chats/{chat}/messages/{message}", ChatID: control.ID, Since: from})
	s.Check("shutdown command is not labelled", len(edits) == 0, "0 message edits", fmt.Sprint(edits))
	n := len(s.SUTMessagesContaining(control.ID, notice))
	s.Check("one shutdown reply", n == 1, "1 reply", fmt.Sprint(n))
	checkStoppedStatus(s, "`shutdown` in the Teams control chat")
	out, code := s.RunCLI(commandLimit, "teams", "start")
	s.Check("pih teams start succeeds", code == 0, "exit 0", out)
}

// cxp sharedhome/stop_everywhere_test.go
func TestStopAndStartFromTheCLI(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "STOP-START", harness.Options{
		Guarantees: []string{"F-XM-4", "R-1", "UX:附录A/服务与运维"},
		Title:      "`cxp teams stop` stops the helper with no Graph traffic until `cxp teams start`, which resumes it: the prompt sent meanwhile is answered once",
		Budget:     150 * time.Second,
		Seam:       stopSeam(),
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "stopstart")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Before the stop "+first, first)
	awaitMessage(s, control.ID, first)
	out, code := s.RunCLI(commandLimit, "teams", "stop")
	s.Check("pih teams stop names the owner and how to restart", code == 0 && strings.Contains(out, "The helper on host-a (pid ") &&
		strings.Contains(out, "To start it again: pih teams start"), "owner and restart command", out)
	waitTeamsDisabled(s)
	from := s.Graph.LastSeq()
	held := s.Token("held")
	post(s, work.ID, "While stopped "+held)
	checkStoppedStatus(s, "`pih teams stop`")
	out, code = s.RunCLI(commandLimit, "teams", "stop")
	s.Check("second stop is a no-op", code == 0 && strings.Contains(out, "Already stopped; nothing changed."), "already stopped", out)
	graph := s.Graph.Requests(fakegraph.RequestFilter{Since: from, Instance: s.SUT.Instance()})
	s.Check("no Graph requests while disabled", len(graph) == 0, "0 requests", fmt.Sprint(len(graph)))
	s.Check("only the first turn ran before start", len(s.Model.RequestTimes()) == 1, "1 turn", fmt.Sprint(len(s.Model.RequestTimes())))

	enqueue(s, fakemodel.Text(answerFor(held)))
	out, code = s.RunCLI(commandLimit, "teams", "start")
	s.Check("pih teams start removes the stop", code == 0, "exit 0", out)
	out, code = s.RunCLI(commandLimit, "teams", "start")
	s.Check("second start is a no-op", code == 0 && strings.Contains(out, "was not stopped"), "was not stopped", out)
	awaitMessage(s, work.ID, answerFor(held))
	awaitMessage(s, control.ID, held)
	assertAnswerOrder(s, work.ID, []string{first, held})
}

func stopSeam() harness.Seam {
	return harness.Seam{Hostname: "host-a", Knobs: map[string]string{"Heartbeat": "500ms"}}
}

func waitTeamsDisabled(s *scenario) {
	s.T.Helper()
	s.Require("the daemon stops Teams processing", commandLimit, func() (bool, string) {
		out := s.SUT.Output()
		return strings.Contains(out, "Teams lease: disabled"), clip(out, 500)
	})
}

func checkStoppedStatus(s *scenario, by string) {
	s.T.Helper()
	const suffix = "). Start again with `pih teams start`."
	res := s.RunCLIAs(commandLimit, harness.CLIAs{Poll: true}, "teams", "status")
	line, _, _ := strings.Cut(res.Stdout, "\n")
	prefix := "Stopped on all machines by " + by + " (host-a, "
	s.Check("status names the stop cause and how to restart", res.Code == 0 && strings.HasPrefix(line, prefix) && strings.HasSuffix(line, suffix),
		prefix+"<time>"+suffix, clip(res.Combined, 500))
}
