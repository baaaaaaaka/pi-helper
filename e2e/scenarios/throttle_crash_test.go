package scenarios

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp crash/throttle_crash_test.go
func TestWriteThrottleSurvivesCrash(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "crash", "THROTTLE-CRASH", harness.Options{
		Guarantees: []string{"R-12", "R-2"},
		Title:      "an answer POST gets 429 Retry-After 12 s, then SIGKILL, restart and a prompt in another chat: no Graph write before the 12 s end, each answer arrives once",
		Budget:     90 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "throttlecrash")
	other, _ := newWorkChat(s, control, "otherchat")
	tok := s.Token("throttled")
	const retryAfter = 12 * time.Second
	fault := s.Graph.AddFault(fakegraph.Fault{
		Name: "answer-429", Kind: fakegraph.FaultStatus, Status: http.StatusTooManyRequests, RetryAfter: retryAfter,
		Method: "POST", ChatID: work.ID, Match: answerPostMatcher(tok), Times: 1,
	})
	enqueue(s, fakemodel.Text(answerFor(tok)))
	post(s, work.ID, "Answer me through the throttle "+tok)
	checkModelPrompt(s, 1, tok)
	s.Require("the answer POST is throttled", commandLimit, func() (bool, string) {
		return fault.Fired() == 1, fmt.Sprintf("fired=%d", fault.Fired())
	})
	// The fault counts when the request arrives; the 429 is recorded once
	// its response is written. The crash comes after the helper had a
	// moment to take the 429 in: a throttle it never received cannot
	// outlive the crash (CI: SIGKILL with the POST still in flight, and
	// the restarted helper rightly knew of no throttle).
	var throttledAt time.Time
	s.Require("the 429 is answered", 10*time.Second, func() (bool, string) {
		for _, r := range s.Graph.Requests(fakegraph.RequestFilter{}) {
			if r.Fault == "answer-429" {
				throttledAt = r.At.Add(r.Duration)
				return true, ""
			}
		}
		return false, "not answered yet"
	})
	pollAfter(s, control.ID)
	s.CrashSUT()
	s.StartSUT()
	// The throttle is account-wide (no scope header): it also holds the
	// acknowledgement and answer of a prompt read after the restart.
	tok2 := s.Token("meanwhile")
	enqueue(s, fakemodel.Text(answerFor(tok2)))
	post(s, other.ID, "Another question during the throttle "+tok2)
	awaitMessage(s, work.ID, answerFor(tok))
	awaitMessage(s, other.ID, answerFor(tok2))
	awaitMessage(s, control.ID, tok)
	awaitMessage(s, control.ID, tok2)

	checkThrottledWrites(s, throttledAt, retryAfter)
	checkThrottledAnswers(s, work.ID, other.ID, tok, tok2)
}

func checkThrottledWrites(s *scenario, throttledAt time.Time, retryAfter time.Duration) {
	until := throttledAt.Add(retryAfter)
	var early []string
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{}) {
		if r.Host != "graph.microsoft.com" || r.Method == "GET" || !r.At.After(throttledAt) || !r.At.Before(until) {
			continue
		}
		early = append(early, fmt.Sprintf("%s %s %.1fs after the 429 (%s)", r.Method, r.Route, r.At.Sub(throttledAt).Seconds(), r.Instance))
	}
	s.Check("no Graph write before the Retry-After ends, across the restart", len(early) == 0,
		fmt.Sprintf("no write within %s of the 429", retryAfter), strings.Join(early, "; "))
}

func checkThrottledAnswers(s *scenario, work, other, tok, tok2 string) {
	for _, c := range []struct{ name, chat, tok string }{{"the throttled answer", work, tok}, {"the answer of the prompt sent meanwhile", other, tok2}} {
		n := 0
		for _, r := range answerPosts(s, c.chat, c.tok) {
			if r.Status >= 200 && r.Status < 300 {
				n++
			}
		}
		calls := countPrompts(s, c.tok)
		s.Check(c.name+" is posted once and Codex ran once", n == 1 && calls == 1,
			"1 accepted answer POST, 1 Codex call", fmt.Sprintf("%d accepted answer POSTs, %d calls", n, calls), s.Transcript(c.chat, 8)...)
	}
}
