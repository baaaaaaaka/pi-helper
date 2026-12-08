package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp sharedhome/stop_everywhere_test.go
func TestShutdownFromTheControlChat(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "SHUTDOWN", harness.Options{
		Guarantees: []string{"F-XM-4", "R-1"},
		Title:      "`shutdown` in the control chat stops the helper on all machines: one reply, then silence; `cxp teams start` resumes it and the command does not run again",
		Seam:       stopSeam(), Budget: 150 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "shutdown")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Before the shutdown "+first, first)
	awaitMessage(s, control.ID, first)
	expectCommand(s, control.ID, "help", "for all commands", "shutdown")
	expectCommand(s, control.ID, "shutdown", "Stopped on all machines", "run pih teams start on any machine")
	waitTeamsDisabled(s)

	from := s.Graph.LastSeq()
	held := s.Token("held")
	post(s, work.ID, "After the shutdown "+held)
	post(s, control.ID, "help")
	checkStoppedStatus(s, "`shutdown` in the Teams control chat")
	assertPeerQuiet(s, s.SUT, from)
	resumeStoppedPrompt(s, held, "start")
	checkResumedPrompt(s, work.ID, held)
	pollAfter(s, control.ID)
	n := len(s.SUTMessagesContaining(control.ID, "Stopped on all machines"))
	s.Check("the shutdown reply is posted once across both runs", n == 1, "1 reply", fmt.Sprint(n))
}

// cxp sharedhome/pause_alias_test.go
func TestPauseAndResumeAreStopAndStart(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "PAUSE-ALIAS", harness.Options{
		Guarantees: []string{"F-TRN-17", "R-40"},
		Title:      "`cxp teams pause [reason]` / `resume` are hidden aliases of `stop` / `start`: the helper stops everywhere and the prompt sent meanwhile is answered once after `resume`",
		Seam:       stopSeam(), Budget: 150 * time.Second,
	})
	modelCount(s, 2)
	help := s.RunCLIAs(commandLimit, harness.CLIAs{Poll: true}, "teams", "--help")
	s.Check("Teams help lists stop and omits the aliases", help.Code == 0 && strings.Contains(help.Stdout, "stop") &&
		!strings.Contains(help.Stdout, "pause") && !strings.Contains(help.Stdout, "resume"), "stop, no pause/resume", help.Stdout)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "pause")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Before the pause "+first, first)
	awaitMessage(s, control.ID, first)
	s.WaitFor("the automatic chat title", commandLimit, func() (bool, string) {
		c, _ := s.Graph.Chat(work.ID)
		return strings.Contains(c.Topic, "Before the pause"), c.Topic
	})
	out, code := s.RunCLI(commandLimit, "teams", "pause", "lunch", "break")
	s.Check("pause uses the stop reply", code == 0 && strings.Contains(out, "To start it again: pih teams start"),
		"exit 0 and restart instruction", out)
	waitTeamsDisabled(s)
	held := s.Token("held")
	post(s, work.ID, "While paused "+held)
	checkStoppedStatus(s, "`pih teams stop`")
	out, code = s.RunCLI(commandLimit, "teams", "pause")
	s.Check("second pause has no effect", code == 0 && strings.Contains(out, "Already stopped; nothing changed."),
		"already stopped", out)
	// The frozen scenario runs both resume commands before launching the owner.
	s.StopSUT()
	resumeStoppedPrompt(s, held, "resume")
	out, code = s.RunCLI(commandLimit, "teams", "resume")
	s.Check("second resume has no effect", code == 0 && strings.Contains(out, "was not stopped"), "was not stopped", out)
	s.StartSUT()
	checkResumedPrompt(s, work.ID, held)
}

func resumeStoppedPrompt(s *scenario, token, command string) {
	s.T.Helper()
	s.Check("no model call for the prompt while stopped", countPrompts(s, token) == 0, "0 calls", fmt.Sprint(countPrompts(s, token)))
	enqueue(s, fakemodel.Text(answerFor(token)))
	out, code := s.RunCLI(commandLimit, "teams", command)
	s.Check("teams "+command+" reenables the helper", code == 0 && strings.Contains(out, "Started the Teams helper again"),
		"exit 0, started", out)
}

func checkResumedPrompt(s *scenario, chat, token string) {
	s.T.Helper()
	checkModelPrompt(s, 2, token)
	awaitMessage(s, chat, answerFor(token))
	assertSingleFinal(s, chat, token)
}
