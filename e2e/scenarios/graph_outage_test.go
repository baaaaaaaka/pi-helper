package scenarios

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp faults/graph_outage_test.go
func TestGraphOutageWhileRunning(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "faults", "GRAPH-OUTAGE", harness.Options{
		Guarantees: []string{"R-11", "R-9", "R-2"},
		Title:      "Graph returns 503 to everything for 25 s: no restart, no storm; afterwards the prompt is answered once and a new local session gets one chat",
		Budget:     120 * time.Second,
		Golden: harness.GoldenOptions{Races: []harness.Race{{
			First:      "Sent while Teams is down",
			Second:     "💬 New local Pi chat detected",
			SecondTail: "✅ Pi finished Chat: 💬 e2ehost - Local session 1 started during the outage",
			Reason:     "independent work completion and local-session discovery recover concurrently after the outage",
		}}},
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	probe := "Probe answer " + s.Token("probe")
	seedLocalSession(s, 10, s.Env.WorkDir(t, "watch-probe"), s.Opts.Now(), "Probe session", probe)
	waitMirrorAnswer(s, probe)
	awaitMessage(s, control.ID, "Pi finished")
	work, _ := newWorkChat(s, control, "outage")
	owner := s.SUT.Instance()
	fault := s.Graph.AddFault(fakegraph.Fault{Name: "graph-down", Kind: fakegraph.FaultStatus,
		Status: http.StatusServiceUnavailable, Host: "graph.microsoft.com"})
	defer fault.Disarm()
	tok, mirrored := s.Token("duringoutage"), s.Token("tui1")
	enqueue(s, fakemodel.Text(answerFor(tok)))
	post(s, work.ID, "Sent while Teams is down "+tok)
	seedLocalSession(s, 11, s.Env.WorkDir(t, "outage-tui-1"), s.Opts.Now(), "Local session 1 started during the outage", "Local answer "+mirrored)
	const outageReads = 5
	s.Require("five Graph requests reach the controlled outage", commandLimit, func() (bool, string) {
		return fault.Fired() >= outageReads, fmt.Sprintf("%d failed requests", fault.Fired())
	})
	s.Check("the helper stays up through the outage", s.SUT.Running() && s.SUT.Instance() == owner, owner, s.SUT.Instance())
	s.Check("the held prompt does not reach Pi while Graph is down", countPrompts(s, tok) == 0, "0 calls", fmt.Sprint(countPrompts(s, tok)))
	fault.Disarm()
	checkModelPrompt(s, 1, tok)
	awaitMessage(s, work.ID, answerFor(tok))
	awaitMessage(s, control.ID, tok)
	assertSingleFinal(s, work.ID, tok)
	local := waitMirrorAnswer(s, mirrored)
	s.Check("the local session is mirrored once", countIn(s, local.ID, mirrored) == 1,
		"one mirrored answer", fmt.Sprint(s.Transcript(local.ID, 5)))
}
