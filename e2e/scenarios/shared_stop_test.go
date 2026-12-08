package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
		Golden: harness.GoldenOptions{Masks: []harness.Mask{restartPickupAdvice()}},
		Title:  "stopped across a restart: a foreground start exits and a service-run helper stands by, with no Graph traffic, until `cxp teams start`",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwnerWithPrompt(s, control, "stoprestart", "Before the stop")
	stopOwnerWithCLI(s)
	run := s.RunCLIAs(commandLimit, harness.CLIAs{Poll: true}, "teams", "run")
	s.Check("a foreground start refuses a stopped installation", run.Code != 0 && strings.Contains(run.Combined, "pih teams start"), "refused with start instructions", run.Combined)
	standby := sharedPeer(s, "B", "host-a")
	testOK(t, standby.Start(s.Ctx()))
	waitLeaseReport(s, standby)
	s.Check("restarted service recognizes the stop", strings.Contains(standby.Output(), "Teams lease: disabled"),
		"disabled lease", standby.Output())
	checkStoppedStandby(s, standby, chat, "While stopped", func() { startFromHostC(s) })
}

// Acquisition races the CLI's read of the last lease holder.
func restartPickupAdvice() harness.Mask {
	const running = "The helper on host-a is running; it resumes within a minute."
	const standby = "No Teams service is installed on this machine. A helper standing by on any machine (the last one ran on host-a) resumes within a minute; if none is, run `pih teams run`, or install the service with `pih teams service install`."
	return harness.Mask{
		Pattern: regexp.MustCompile(`(?m)^   stdout\| (?:` + regexp.QuoteMeta(running) + `|` + regexp.QuoteMeta(standby) + `)$`),
		Replace: "   stdout| <helper pickup advice>",
		Reason:  "standby lease acquisition races the CLI pickup advice read",
	}
}

func TestStopOnASharedHomeKeepsTheStandbyIdle(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "STOP-SHARED", harness.Options{
		Guarantees: []string{"F-XM-4", "F-XM-1"}, Budget: leaseScenarioLimit, Seam: stopSeam(),
		Title: "shared home: `cxp teams stop` stops the owner and the other host's standby does not take over; after `cxp teams start` it does, and answers once",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "stopshared")
	b := startStandby(s, "B", "host-b")
	stopOwnerWithCLI(s)
	checkStoppedStatus(s, "`pih teams stop`")
	checkStoppedStandby(s, b, chat, "While stopped", func() { startFromHostC(s) })
	checkOwnerNotice(s, control.ID, "host-b")
}

// cxp sharedhome/service_standby_test.go
func TestServiceChildStandsByInsteadOfRestarting(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "SERVICE-STANDBY", harness.Options{
		Guarantees: []string{"F-XM-4", "F-XM-1"}, Budget: leaseScenarioLimit, Seam: stopSeam(),
		Title: "a service-run helper refused by a live owner or the kill-switch file stands by in-process with no Graph traffic, and takes over once the refusal is gone",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "svcstandby")
	b := startStandby(s, "B", "host-b")
	initial := b.Instance()
	disabled := filepath.Join(filepath.Dir(entryStore(s)), "DISABLED")
	testOK(t, os.WriteFile(disabled, nil, 0o600))
	waitTeamsDisabled(s)
	s.Require("the same service child observes the stop file", commandLimit, func() (bool, string) {
		return b.Running() && strings.Contains(b.Output(), "Teams lease: disabled"), b.Output()
	})
	run := s.RunCLIAs(commandLimit, harness.CLIAs{Hostname: "host-c", Poll: true}, "teams", "run")
	s.Check("a foreground helper on another host also refuses to run while disabled",
		run.Code != 0 && strings.Contains(run.Combined, "pih teams start"), "refused with start instructions", run.Combined)
	checkStoppedStandby(s, b, chat, "While disabled", func() { testOK(t, os.Remove(disabled)) })
	s.Check("the same service child takes over", b.Running() && initial == b.Instance(), initial, b.Instance())
	checkOwnerNotice(s, control.ID, "host-b")
}

func stopOwnerWithCLI(s *scenario) {
	s.T.Helper()
	out, code := s.RunCLI(commandLimit, "teams", "stop")
	s.Check("stop confirms the disabled state and how to resume", code == 0 && strings.Contains(out, "pih teams start"), "exit 0 with start instructions", out)
	waitTeamsDisabled(s)
}

func checkStoppedStandby(s *scenario, peer harness.SUT, chat, prompt string, resume func()) {
	s.T.Helper()
	token := s.Token("held")
	post(s, chat, prompt+" "+token)
	s.Check("service process remains on standby with no model call", peer.Running() && !servesTeams(peer) && countPrompts(s, token) == 0,
		"running, not owner, 0 calls", peer.Output())
	assertPeerQuiet(s, peer, 0)
	enqueue(s, fakemodel.Text(answerFor(token)))
	from := s.Graph.LastSeq()
	resume()
	awaitMessage(s, chat, answerFor(token))
	sent := s.Graph.Requests(fakegraph.RequestFilter{Since: from, Method: "POST", ChatID: chat, Instance: peer.Instance()})
	s.Check("the waiting service sends the held answer once", len(sent) > 0 && countPrompts(s, token) == 1, "one execution by standby", fmt.Sprint(sent))
	assertSingleFinal(s, chat, token)
}

func startFromHostC(s *scenario) {
	s.T.Helper()
	run := s.RunCLIAs(commandLimit, harness.CLIAs{Hostname: "host-c"}, "teams", "start")
	s.Check("another host removes the stop", run.Code == 0, "exit 0", run.Combined)
}
