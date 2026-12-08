package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp entry/run_once_test.go
func TestRunOnce(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "RUN-ONCE", harness.Options{
		Guarantees: []string{"F-CLI-10", "F-CLI-3"},
		Title:      "`cxp teams run --once`: one poll, the prompt it finds answered once, then exit 0; the next helper does not answer it again",
		Budget:     180 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat, _ := newWorkChat(s, control, "once")
	pollAfter(s, control.ID)
	s.StopSUT()

	first := s.Token("first")
	enqueue(s, fakemodel.Text(answerFor(first)))
	post(s, chat.ID, "While no helper runs "+first)
	once := s.NewPeer("once", harness.PeerOptions{Args: []string{"--once"}})
	if err := once.Start(s.Ctx()); err != nil {
		t.Fatalf("start --once: %v", err)
	}
	exited := s.Poll(commandLimit, func() bool { return !once.Running() })
	s.Check("`run --once` exits by itself, with status 0", exited && once.ExitErr() == nil, "exited, status 0",
		fmt.Sprintf("exited=%v err=%v", exited, once.ExitErr()), clipTail(once.Output(), 400))
	s.Check("it says the cycle is complete", strings.Contains(once.Output(), "Teams poll cycle complete (--once); exiting"),
		"Teams poll cycle complete (--once); exiting", clipTail(once.Output(), 400))
	posts := answerPosts(s, chat.ID, first)
	s.Check("the prompt sent while no helper ran is answered once by `run --once`", len(posts) == 1 && countPrompts(s, first) == 1,
		"1 answer, 1 turn", fmt.Sprintf("posts=%d turns=%d", len(posts), countPrompts(s, first)))

	from := s.Graph.LastSeq()
	held := s.Token("held")
	post(s, chat.ID, "After --once exited "+held)

	var after []string
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Since: from}) {
		if strings.HasPrefix(r.Instance, "pih-") && r.Instance != "pih-cli" {
			after = append(after, r.Instance+" "+r.Route)
		}
	}
	s.Check("nothing reads Teams after `run --once` exited", len(after) == 0, "0 helper requests", fmt.Sprintf("%d: %q", len(after), after))

	enqueue(s, fakemodel.Text(answerFor(held)))
	s.StartSUT()
	_, ok := s.WaitSUTMessage(chat.ID, answerFor(held), commandLimit)
	s.Check("the next helper answers the newer prompt", ok, "answered", fmt.Sprint(ok))
	pollAfter(s, control.ID)
	s.Check("the prompt `run --once` answered is not answered again", len(answerPosts(s, chat.ID, first)) == 1 && countPrompts(s, first) == 1,
		"1 answer, 1 turn", fmt.Sprintf("posts=%d turns=%d", len(answerPosts(s, chat.ID, first)), countPrompts(s, first)))
}

func clipTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
