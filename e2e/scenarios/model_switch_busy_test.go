package scenarios

import (
	"fmt"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/model_switch_busy_test.go. R3 uses the Pi SDK's next-call
// settings and keeps the active request in progress.
func TestModelSwitchWhileBusy(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "MODEL-SWITCH-BUSY", harness.Options{
		Guarantees: []string{"R-31", "UX:C4", "UX:R3"},
		Title:      "busy model/effort switch automatically continues the same thread without replay; queued work waits and settings survive restart",
		Budget:     120 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "modelbusy")
	original := s.Token("running")
	active := fakemodel.NewBarrier()
	enqueue(s, active, fakemodel.Text("E2EANSWER-resumed task completed "+original))
	post(s, work.ID, "Long task "+original)
	awaitBarrier(s, active)
	checkModelPrompt(s, 1, original)
	checkModelProfile(s, 1, "probe", "medium")
	expectCommand(s, work.ID, "model use fake/quick low", "Model profile switched")
	queued := s.Token("queued")
	enqueue(s, fakemodel.Text(answerFor(queued)))
	post(s, work.ID, "helper queue Next task "+queued)
	s.Require("queued request acknowledged", commandLimit, func() (bool, string) {
		return len(promptConfirmations(s, work.ID, "Queued.")) == 1, "waiting for queue receipt"
	})
	s.Check("switch applies to the next call", s.Model.InFlight() == 1 && len(s.Model.RequestTimes()) == 1,
		"original request still active, queued request pending", fmt.Sprint(s.Model.InFlight(), len(s.Model.RequestTimes())))
	active.Release()
	awaitMessage(s, work.ID, "E2EANSWER-resumed task completed "+original)
	awaitMessage(s, work.ID, answerFor(queued))
	awaitMessage(s, control.ID, "Request: Next task "+queued)
	checkModelPrompt(s, 2, queued)
	checkModelProfile(s, 2, "quick", "low")
	s.Check("only one answer to the original task", len(answerPosts(s, work.ID, original)) == 1, "1 answer", s.OutputTail(300))

	s.CrashSUT()
	s.StartSUT()
	after := s.Token("aftercrash")
	answerPrompt(s, work.ID, "After the crash "+after, after)
	awaitMessage(s, control.ID, after)
	checkModelProfile(s, 3, "quick", "low")
}
