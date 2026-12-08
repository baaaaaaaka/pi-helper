package scenarios

import (
	"fmt"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp lifecycle/control_park_test.go
func TestControlChatPark(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "lifecycle", "PARK-CTL", harness.Options{
		Guarantees: []string{"F-CTL-12", "F-WRK-6", "F-WRK-7", "UX:附录A/追平与镜像"},
		Title:      "`park <id>` from the control chat: acknowledged, no reads, no turns until `r <id>`",
		Budget:     120 * time.Second,
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "park-ctl")
	warm := s.Token("warm")
	answerPrompt(s, work.ID, "First task "+warm, warm)
	awaitMessage(s, control.ID, warm)
	id := sessionID(s, work.ID)
	if id == "" {
		t.Fatal("session ID missing from the Work chat")
	}
	expectCommand(s, control.ID, "park "+id, "Parked "+id+": its chat is no longer read.")
	pollAfter(s, control.ID)
	start := s.Graph.LastSeq()
	held := s.Token("held")
	post(s, work.ID, "Typed while asleep "+held)
	const controlPollsWhileParked = 4
	for range controlPollsWhileParked {
		pollAfter(s, control.ID)
	}
	reads := s.Graph.Requests(fakegraph.RequestFilter{Route: "GET /chats/{chat}/messages", ChatID: work.ID, Since: start})
	s.Check("parked work chat gets no Graph reads", len(reads) == 0, "0 reads", fmt.Sprint(reads))
	s.Check("parked prompt does not run before wake", len(s.Model.RequestTimes()) == 1, "only the first turn ran", fmt.Sprint(len(s.Model.RequestTimes())))
	enqueue(s, fakemodel.Text(answerFor(held)))
	post(s, control.ID, "r "+id)
	awaitMessage(s, work.ID, answerFor(held))
	awaitMessage(s, control.ID, held)
	assertAnswerOrder(s, work.ID, []string{warm, held})
	modelCount(s, 2)
}
