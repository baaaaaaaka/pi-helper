package scenarios

import (
	"fmt"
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
	modelCount(s, 4)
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
	askWork(s, control.ID, work.ID, "second")
	s.Check("restart does not create a second cosmetic call", len(s.Model.RequestTimes()) == 3, "3 model calls", fmt.Sprint(len(s.Model.RequestTimes())))
	expectCommand(s, work.ID, "helper rename My choice", "Work chat renamed.")
	askWork(s, control.ID, work.ID, "third")
	expectWorkTopic(s, work.ID, "My choice")
}

func TestGeneratedTitleDoesNotDelayAnswers(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-TITLE-HELD", harness.Options{
		Title: "held title never delays answers or manual rename; cancellation is cleaned up", Budget: 100 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "held-title")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	startTitleTurn(s, control.ID, work.ID, "A task with a held cosmetic request", "", gate)
	expectCommand(s, work.ID, "helper rename Owner title", "Work chat renamed.")
	gate.Release()
	askWork(s, control.ID, work.ID, "second")
	expectWorkTopic(s, work.ID, "Owner title")
	s.Check("manual rename cancels the title without a retry", len(s.Model.RequestTimes()) == 3, "3 calls", fmt.Sprint(len(s.Model.RequestTimes())))
}

func TestGeneratedTitleNotRecoveredAfterRestart(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-TITLE-RESTART", harness.Options{
		Title: "restart cancels held naming without replaying a naming task", Budget: 100 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "title-restart")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	startTitleTurn(s, control.ID, work.ID, "First task before restart", "", gate)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	gate.Release()
	s.StartSUT()
	askWork(s, control.ID, work.ID, "second")
	s.Check("restart does not recover cosmetic work", len(s.Model.RequestTimes()) == 3, "3 calls", fmt.Sprint(len(s.Model.RequestTimes())))
}

func startTitleTurn(s *scenario, control, work, text, initialTitle string, gate *fakemodel.Barrier) {
	s.T.Helper()
	token := s.Token("first")
	enqueue(s, fakemodel.Text(answerFor(token)))
	enqueue(s, gate, fakemodel.Text("{\"title\":\"登录修复\"}"))
	post(s, work, text+" "+token)
	awaitMessage(s, work, answerFor(token))
	awaitMessage(s, control, token)
	if initialTitle == "" {
		initialTitle = text + " " + token
	}
	expectWorkTopic(s, work, initialTitle)
	awaitBarrier(s, gate)
	call := modelRequest(s, 2)
	s.Check("the cosmetic model request has the unwrapped task", strings.Contains(call.Body, text) && !strings.Contains(call.Body, "Teams helper safety:"),
		"isolated first task", clip(call.Body, 420))
}
