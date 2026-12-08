package scenarios

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

var commandTurnRef = regexp.MustCompile(`turn-[0-9]+`)

// cxp turns/turn_commands_test.go
func TestCancelCommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "CANCEL-CMDS", harness.Options{
		Guarantees: []string{"F-TRN-3", "R-20"},
		Title:      "`helper cancel last|queued|running|all|<turn-id>`: named prompts, refusals, one reply each, cancelled prompts never run",
		Budget:     120 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "cancel-cmds")
	run := s.Token("run")
	barrier := fakemodel.NewBarrier()
	defer barrier.Release()
	enqueue(s, barrier, fakemodel.Text("LATE-ANSWER-SHOULD-NOT-APPEAR "+run))
	post(s, work.ID, "Running job "+run)
	awaitBarrier(s, barrier)
	checkModelPrompt(s, 1, run)

	var queued [3]string
	for i := range queued {
		queued[i] = s.Token(fmt.Sprintf("q%d", i+1))
		post(s, work.ID, "helper queue Queued job "+queued[i])
		awaitQueuedPrompt(s, work.ID, "Queued job "+queued[i])
	}
	checkCancelSelectors(s, work.ID, queued)
	expectCommand(s, work.ID, "helper cancel all", "cancel all requested", "Running job "+run, "No queued prompts remain")
	awaitMessage(s, work.ID, "Pi request canceled.")
	expectCommand(s, work.ID, "helper cancel", "Nothing to cancel", "helper cancel <turn-id>")
	barrier.Release()
	next := s.Token("next")
	answerPrompt(s, work.ID, "Next request "+next, next)
	awaitMessage(s, control.ID, next)
	for _, token := range queued {
		s.Check("canceled request never reaches Pi: "+token, countPrompts(s, token) == 0, "0 calls", fmt.Sprint(countPrompts(s, token)))
	}
	s.Check("running request ends once as canceled without a late final",
		countIn(s, work.ID, "Pi request canceled.") == 1 && countIn(s, work.ID, "LATE-ANSWER") == 0, "1 cancel, 0 finals", fmt.Sprint(s.Transcript(work.ID, 12)))
}

func checkCancelSelectors(s *scenario, chat string, queued [3]string) {
	last := expectCommand(s, chat, "helper cancel last", "turn canceled:", "Canceled prompt: Queued job "+queued[2],
		"Still queued:", "Queued job "+queued[0], "Queued job "+queued[1])
	lastRef := commandTurnRef.FindString(last)
	if lastRef == "" {
		s.T.Fatalf("cancel reply did not name a turn: %s", last)
	}
	var n int
	_, err := fmt.Sscanf(lastRef, "turn-%d", &n)
	testOK(s.T, err)
	second := fmt.Sprintf("turn-%d", n-1)
	expectCommand(s, chat, "helper cancel "+second, "turn canceled:", second, "Canceled prompt: Queued job "+queued[1])
	expectCommand(s, chat, "!cancel "+second, "cannot be canceled", second)
	expectCommand(s, chat, "helper cancel turn-999999", "turn not found in this session")
	expectCommand(s, chat, "helper cancel queued", "turn canceled:", "Canceled prompt: Queued job "+queued[0], "No other prompts are queued")
	expectCommand(s, chat, "helper cancel queued", "no queued turn is available")
	for _, tok := range queued {
		notice := "Canceled prompt: Queued job " + tok
		s.Check("one cancel reply per prompt", countIn(s, chat, notice) == 1, "1", fmt.Sprint(countIn(s, chat, notice)))
	}
}

// cxp turns/turn_commands_test.go
func TestRetryCommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "RETRY-CMDS", harness.Options{
		Guarantees: []string{"F-TRN-4", "F-TRN-5"},
		Title:      "`helper retry last|<turn-id>`: failed and interrupted prompts run again once; refusals for answered, retried and unknown turns",
		Budget:     150 * time.Second,
	})
	modelCount(s, 4)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "retry-cmds")
	fail := s.Token("fail")
	testOK(t, s.Model.Enqueue(fakemodel.Reply{Status: http.StatusBadRequest, Error: "scripted model failure"}))
	post(s, work.ID, "Flaky job "+fail)
	checkModelPrompt(s, 1, fail)
	notice := awaitReply(s, work.ID, "the request did not finish")
	s.Check("first failure names the retry and does not automatically rerun", strings.Contains(notice, "helper retry last") &&
		countPrompts(s, fail) == 1, "one failure and one call", notice)
	checkRetrySelectors(s, work.ID, fail)
	awaitMessage(s, control.ID, fail)

	lost := s.Token("lost")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate)
	post(s, work.ID, "Long job "+lost)
	awaitBarrier(s, gate)
	checkModelPrompt(s, 3, lost)
	s.CrashSUT()
	s.StartSUT()
	gate.Release()
	notice = awaitReply(s, work.ID, "Pi request interrupted")
	s.Check("interruption recommends manual retry", strings.Contains(notice, "helper retry last"), "helper retry last", notice)
	enqueue(s, fakemodel.Text(answerFor(lost)))
	expectCommand(s, work.ID, "helper retry last", "Prompt: Long job "+lost)
	checkModelPrompt(s, 4, lost)
	awaitMessage(s, work.ID, answerFor(lost))
	awaitMessage(s, control.ID, lost)
	checkSingleRetry(s, work.ID, lost)
	s.Check("one interruption notice", countIn(s, work.ID, "Pi request interrupted") == 1, "1 notice", fmt.Sprint(s.Transcript(work.ID, 12)))
}

func checkRetrySelectors(s *scenario, chat, token string) {
	enqueue(s, fakemodel.Text(answerFor(token)))
	reply := expectCommand(s, chat, "helper retry last", "again as", "Prompt: Flaky job "+token)
	refs := commandTurnRef.FindAllString(reply, 2)
	if len(refs) != 2 || refs[0] == refs[1] {
		s.T.Fatalf("retry did not name two distinct turns: %s", reply)
	}
	checkModelPrompt(s, 2, token)
	awaitMessage(s, chat, answerFor(token))
	expectCommand(s, chat, "helper retry last", "no failed or interrupted turn is available")
	expectCommand(s, chat, "helper retry "+refs[0], "already run again as "+refs[1])
	expectCommand(s, chat, "!retry "+refs[1], "only failed or interrupted turns can be retried")
	expectCommand(s, chat, "helper retry turn-999999", "turn not found")
	expectCommand(s, chat, "helper retry", "usage:", "helper retry last")
	checkSingleRetry(s, chat, token)
}

func checkSingleRetry(s *scenario, chat, token string) {
	s.Check("original attempt and manual retry produce a single final",
		countPrompts(s, token) == 2 && countIn(s, chat, answerFor(token)) == 1,
		"2 calls, 1 final", fmt.Sprint(s.Transcript(chat, 10)))
}

func awaitReply(s *scenario, chat, text string) string {
	s.T.Helper()
	msg, ok := s.WaitSUTMessage(chat, text, commandLimit)
	if !ok {
		s.T.FailNow()
	}
	return harness.NormalizeSpace(msg.PlainText())
}
