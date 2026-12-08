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

// cxp faults/r11_r12_isolation_test.go.
func TestR11_BadChatDoesNotBlockOthers(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "faults", "R-11", harness.Options{
		Guarantees: []string{"R-11", "R-21"},
		Title:      "persistent 503 on one chat's message list does not delay another chat",
		Budget:     120 * time.Second,
	})
	control := readyControlChat(s)
	bad, _ := newWorkChat(s, control, "r11-bad")
	good, _ := newWorkChat(s, control, "r11-good")

	base := s.Token("baseline")
	answerPrompt(s, good.ID, "Baseline "+base, base)
	awaitMessage(s, control.ID, base)
	fault := s.Graph.AddFault(fakegraph.Fault{
		Name: "bad-chat-503", Kind: fakegraph.FaultStatus, Status: http.StatusServiceUnavailable,
		Method: "GET", Route: "GET /chats/{chat}/messages", ChatID: bad.ID,
	})
	badTok := s.Token("inbad")
	post(s, bad.ID, "Stuck chat message "+badTok)
	s.Require("SUT hits the broken chat", commandLimit, func() (bool, string) {
		return fault.Fired() >= 2, fmt.Sprintf("%d faulted reads", fault.Fired())
	})
	goodTok := s.Token("ingood")
	answerPrompt(s, good.ID, "Healthy chat message "+goodTok, goodTok)
	awaitMessage(s, control.ID, goodTok)
	s.Check("R-11 broken chat does not submit its message", countPrompts(s, badTok) == 0, "0 model calls", fmt.Sprint(countPrompts(s, badTok)))
	modelCount(s, 2)
}

func TestR12_Read429DoesNotBlockWrites(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "faults", "R-12", harness.Options{
		Guarantees: []string{"R-12"},
		Title:      "all message-list reads throttled (429, Retry-After 30s) while answers are pending",
		Budget:     120 * time.Second,
		Golden: harness.GoldenOptions{Races: []harness.Race{{
			First: "Pending answer E2E-R12-pendingA-1", Second: "Pending answer E2E-R12-pendingB-2",
			Reason: "independent answers can finish in either order",
		}}},
	})
	control := readyControlChat(s)
	a, _ := newWorkChat(s, control, "r12-a")
	b, _ := newWorkChat(s, control, "r12-b")
	tokA, tokB := s.Token("pendingA"), s.Token("pendingB")
	gateA, gateB := fakemodel.NewBarrier(), fakemodel.NewBarrier()
	defer gateA.Release()
	defer gateB.Release()
	holdAnswer(s, a.ID, tokA, gateA)
	holdAnswer(s, b.ID, tokB, gateB)

	throttle := s.Graph.AddFault(fakegraph.Fault{
		Name: "read-429", Kind: fakegraph.FaultStatus, Status: http.StatusTooManyRequests, RetryAfter: 30 * time.Second,
		Method: "GET", Route: "GET /chats/{chat}/messages",
	})
	defer throttle.Disarm()
	s.Require("SUT sees the read throttle", commandLimit, func() (bool, string) {
		return throttle.Fired() >= 1, "no throttled read yet"
	})
	gateA.Release()
	gateB.Release()
	awaitMessage(s, a.ID, answerFor(tokA))
	awaitMessage(s, b.ID, answerFor(tokB))
	awaitMessage(s, control.ID, tokA)
	awaitMessage(s, control.ID, tokB)
	modelCount(s, 2)
}

func holdAnswer(s *scenario, chat, token string, gate *fakemodel.Barrier) {
	s.T.Helper()
	enqueue(s, gate, fakemodel.Text(answerFor(token)))
	post(s, chat, "Pending answer "+token)
	awaitBarrier(s, gate)
	if !waitPromptConfirmation(s, chat, "Request accepted.", commandLimit) {
		s.T.FailNow()
	}
}
