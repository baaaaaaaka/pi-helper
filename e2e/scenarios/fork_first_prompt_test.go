package scenarios

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

func TestForkFirstPromptWithStaleActivity(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "FORK-FIRST-PROMPT", harness.Options{
		Guarantees: []string{"F-WRK-10", "R-41"},
		Title:      "the parent and child each acknowledge and complete a prompt from one poll after fork with stale activity previews",
		Interval:   time.Second,
		Graph:      fakegraph.Options{PreviewLag: time.Hour},
		Golden:     harness.GoldenOptions{Skip: "assert first-poll admission with stale Graph previews"},
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	parent, _ := newWorkChat(s, control, "fork-stale-preview")
	forkAsk(s, control.ID, parent.ID, "before")
	child := requestFork(s, parent.ID, "helper fork")
	if _, ok := s.WaitPolled(child.ID, 0, commandLimit); !ok {
		t.FailNow()
	}
	awaitForkMessage(s, child.ID, forkHistoryMarker)

	childToken := answerFromFirstPoll(s, child.ID, 2)
	parentToken := answerFromFirstPoll(s, parent.ID, 3)
	s.Check("answers stay in their own chats", countIn(s, parent.ID, answerFor(childToken)) == 0 &&
		countIn(s, child.ID, answerFor(parentToken)) == 0,
		"each answer in its own chat", strings.Join(s.Transcript(child.ID, 8), "\n"))
}

func answerFromFirstPoll(s *scenario, chat string, modelCall int) string {
	s.T.Helper()
	token := s.Token("after-fork")
	enqueue(s, fakemodel.Text(answerFor(token)))
	message, release := postForOnePoll(s, chat, "Please answer "+token)
	defer release()
	if !s.WaitFor("receipt appended to "+token, commandLimit, func() (bool, string) {
		for _, receipt := range promptConfirmations(s, chat, "Request accepted") {
			if receipt.ID == message.ID {
				return true, "receipt appended"
			}
		}
		return false, "receipt pending"
	}) {
		s.T.FailNow()
	}
	checkModelPrompt(s, modelCall, token)
	awaitMessage(s, chat, answerFor(token))
	assertSingleFinal(s, chat, token)
	return token
}

// Hold later reads so a second poll cannot mask a failure of the first.
func postForOnePoll(s *scenario, chat, prompt string) (fakegraph.Message, func()) {
	s.T.Helper()
	var mu sync.Mutex
	mu.Lock()
	var from int64
	release := make(chan struct{})
	fault := s.Graph.AddFault(fakegraph.Fault{
		Name: "hold later work chat polls", Route: "GET /chats/{chat}/messages", ChatID: chat,
		Kind: fakegraph.FaultLatency, Skip: 1,
		Match: func(r fakegraph.Request) bool {
			mu.Lock()
			defer mu.Unlock()
			return r.Seq > from
		},
		Pause: func(ctx context.Context) {
			select {
			case <-ctx.Done():
			case <-release:
			}
		},
	})
	from = s.Graph.LastSeq()
	message, err := s.Graph.PostAsUser(chat, prompt)
	mu.Unlock()
	unblock := func() {
		close(release)
		fault.Disarm()
	}
	if err != nil {
		unblock()
		s.T.Fatal(err)
	}
	return message, unblock
}
