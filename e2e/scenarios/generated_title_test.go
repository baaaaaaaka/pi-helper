package scenarios

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp edits/generated_title_test.go
func TestGeneratedTitle(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-GENERATED-TITLE", harness.Options{
		Title: "new work chat gets one isolated title; persisted name and manual rename survive restart", Budget: 120 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "generated-title")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	startTitleTurn(s, control.ID, work.ID, "Fix the login flow and add regression coverage", "Fix the login flow and add regression coverage E2E-EDITGENERA", gate)
	gate.Release()
	expectWorkTopic(s, work.ID, "登录修复")
	path := onePiSession(s)
	body, err := readDocument(path)
	testOK(t, err)
	s.Check("the title is saved on the original Pi session", strings.Contains(body, "session_info") && strings.Contains(body, "登录修复"), "named Pi session", clipTail(body, 500))

	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	s.StartSUT()
	answerTitleTurn(s, control.ID, work.ID, "Continue the tests", "second")
	checkSingleTitleRequest(s)
	expectCommand(s, work.ID, "helper rename My choice", "Work chat renamed.")
	answerTitleTurn(s, control.ID, work.ID, "One more task", "third")
	expectWorkTopic(s, work.ID, "My choice")
}

func TestGeneratedTitleDoesNotDelayAnswers(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-TITLE-HELD", harness.Options{
		Title: "held title never delays answers or manual rename; cancellation is cleaned up", Budget: 100 * time.Second,
		Golden: harness.GoldenOptions{Masks: []harness.Mask{{
			Pattern: regexp.MustCompile(`(<strong>Chat:</strong> )[^<]*(<br>)`),
			Replace: "${1}<chat title>${2}",
			Reason:  "the completion notice snapshots the chat title while the asynchronous title update is pending",
		}}},
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "held-title")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	startTitleTurn(s, control.ID, work.ID, "A task with a held cosmetic request", "", gate)
	expectCommand(s, work.ID, "helper rename Owner title", "Work chat renamed.")
	checkTitleStopped(s)
	answerTitleTurn(s, control.ID, work.ID, "Another task", "second")
	gate.Release()
	expectWorkTopic(s, work.ID, "Owner title")
	checkSingleTitleRequest(s)
}

func TestGeneratedTitleNotRecoveredAfterRestart(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-TITLE-RESTART", harness.Options{
		Title: "restart cancels held naming without replaying a naming task", Budget: 100 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "title-restart")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	startTitleTurn(s, control.ID, work.ID, "First task before restart", "", gate)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	checkTitleStopped(s)
	gate.Release()
	s.StartSUT()
	answerTitleTurn(s, control.ID, work.ID, "Next task after restart", "second")
	checkSingleTitleRequest(s)
}

func startTitleTurn(s *scenario, control, work, text, initialTitle string, gate *fakemodel.Barrier) {
	s.T.Helper()
	token := s.Token("first")
	enqueue(s, fakemodel.Text(answerFor(token)))
	testOK(s.T, s.Model.SetTitleReply(fakemodel.Reply{Steps: []fakemodel.Step{gate, fakemodel.Text("{\"title\":\"登录修复\"}")}}))
	post(s, work, text+" "+token)
	awaitMessage(s, work, answerFor(token))
	awaitMessage(s, control, token)
	if initialTitle == "" {
		initialTitle = text + " " + token
	}
	expectWorkTopic(s, work, initialTitle)
	awaitBarrier(s, gate)
	call, _ := s.Model.TitleRequest()
	var request struct {
		Messages []json.RawMessage
		Tools    []json.RawMessage
	}
	testOK(s.T, json.Unmarshal([]byte(call.Body), &request))
	s.Check("the cosmetic model request has only the unwrapped task and no tools",
		len(request.Messages) == 1 && len(request.Tools) == 0 && strings.Contains(call.Body, text) && !strings.Contains(call.Body, "Teams helper safety:"),
		"isolated first task", clip(call.Body, 420))
}

func answerTitleTurn(s *scenario, control, work, text, label string) {
	s.T.Helper()
	token := s.Token(label)
	answerPrompt(s, work, text+" "+token, token)
	awaitMessage(s, control, token)
}

func checkTitleStopped(s *scenario) {
	s.T.Helper()
	s.Require("the held model request was cancelled", commandLimit, func() (bool, string) {
		n := s.Model.InFlight()
		return n == 0, fmt.Sprintf("%d model requests active", n)
	})
}

func checkSingleTitleRequest(s *scenario) {
	s.T.Helper()
	_, count := s.Model.TitleRequest()
	s.Check("only one cosmetic model request", count == 1, "1 title call", fmt.Sprint(count))
}
