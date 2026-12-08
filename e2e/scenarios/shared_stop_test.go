package scenarios

import (
	"fmt"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp sharedhome/stop_everywhere_test.go
func TestStoppedAcrossAHelperRestart(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "STOP-RESTART", harness.Options{
		Guarantees: []string{"F-XM-4"}, Budget: leaseScenarioLimit, Seam: stopSeam(),
		Title: "a persistent stop survives both a foreground run and a service restart",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "stop-restart")
	stopOwnerWithCLI(s)
	run := s.RunCLIAs(commandLimit, harness.CLIAs{Poll: true}, "teams", "run")
	s.Check("a foreground start refuses a stopped installation", run.Code != 0 && strings.Contains(run.Combined, "pih teams start"), "refused with start instructions", run.Combined)
	standby := startStandby(s, "B", "host-b")
	checkStoppedStandby(s, standby, chat)
}

func TestStopOnASharedHomeKeepsTheStandbyIdle(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "STOP-SHARED", harness.Options{
		Guarantees: []string{"F-XM-4", "F-XM-1"}, Budget: leaseScenarioLimit, Seam: stopSeam(),
		Title: "a standby stays idle after the owner is stopped and starts only when a third host reenables Teams",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "stop-shared")
	b := startStandby(s, "B", "host-b")
	stopOwnerWithCLI(s)
	checkStoppedStatus(s, "pih teams stop")
	checkStoppedStandby(s, b, chat)
	checkOwnerNotice(s, control.ID, "host-b")
}

// cxp sharedhome/service_standby_test.go
func TestServiceChildStandsByInsteadOfRestarting(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "SERVICE-STANDBY", harness.Options{
		Guarantees: []string{"F-XM-4", "F-XM-1"}, Budget: leaseScenarioLimit, Seam: stopSeam(),
		Title: "the same service process waits for a live owner and a kill switch before taking over",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "service-standby")
	b := startStandby(s, "B", "host-b")
	initial := b.Instance()
	stopOwnerWithCLI(s)
	checkStoppedStandby(s, b, chat)
	s.Check("the same service child takes over", b.Running() && initial == b.Instance(), initial, b.Instance())
	checkOwnerNotice(s, control.ID, "host-b")
}

func stopOwnerWithCLI(s *scenario) {
	s.T.Helper()
	out, code := s.RunCLI(commandLimit, "teams", "stop")
	s.Check("stop confirms the disabled state and how to resume", code == 0 && strings.Contains(out, "pih teams start"), "exit 0 with start instructions", out)
	waitTeamsDisabled(s)
}

func checkStoppedStandby(s *scenario, peer harness.SUT, chat string) {
	s.T.Helper()
	token := s.Token("held")
	post(s, chat, "While stopped "+token)
	s.Check("service process remains on standby with no model call", peer.Running() && !servesTeams(peer) && countPrompts(s, token) == 0,
		"running, not owner, 0 calls", peer.Output())
	assertPeerQuiet(s, peer, 0)
	enqueue(s, fakemodel.Text(answerFor(token)))
	from := s.Graph.LastSeq()
	run := s.RunCLIAs(commandLimit, harness.CLIAs{Hostname: "host-c"}, "teams", "start")
	s.Check("another host removes the stop", run.Code == 0, "exit 0", run.Combined)
	awaitMessage(s, chat, answerFor(token))
	sent := s.Graph.Requests(fakegraph.RequestFilter{Since: from, Method: "POST", ChatID: chat, Instance: peer.Instance()})
	s.Check("the waiting service sends the held answer once", len(sent) > 0 && countPrompts(s, token) == 1, "one execution by standby", fmt.Sprint(sent))
	assertSingleFinal(s, chat, token)
}
