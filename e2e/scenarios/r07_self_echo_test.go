package scenarios

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp inbound/r07_self_echo_test.go

// R-7: the helper's own output never becomes input, genuine user text that
// merely looks like helper output still runs, and a message from another
// helper instance on the same account does not start a message loop.
func TestR07_NoSelfEchoNoPingPong(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "inbound", "R-7", harness.Options{
		Guarantees: []string{"R-7", "R-3", "INC-02"},
		Title:      "own posts never trigger Codex; look-alike user text does; another instance causes no loop",
		Budget:     120 * time.Second,
	})
	modelCount(s, 2)

	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r07")

	// Phase 1: a normal turn, then several polls over the helper's own
	// messages (ACK, start notice, answer containing the prompt token).
	tok := s.Token("prompt")
	answerPrompt(s, work.ID, "Normal request "+tok, tok)
	awaitMessage(s, control.ID, tok)
	seq := s.Graph.LastSeq()
	for i := 0; i < 3; i++ {
		next, ok := s.WaitPolled(work.ID, seq, 20*time.Second)
		if !ok {
			break
		}
		seq = next
	}
	own := countPrompts(s, tok)
	s.Check("R-7 helper's own posts never start a turn", own == 1 && len(s.Model.RequestTimes()) == 1,
		"1 Codex call in total", fmt.Sprintf("%d calls with the prompt token, %d calls total", own, len(s.Model.RequestTimes())), s.Transcript(work.ID, 20)...)

	// Phase 2: the user types text that looks like helper output.
	look := s.Token("lookalike")
	answerPrompt(s, work.ID, "🔧 Helper: please summarise "+look, look)
	awaitMessage(s, control.ID, look)
	n := countPrompts(s, look)
	s.Check("R-7 genuine user text that looks like helper output still runs", n == 1, "1 Codex call", fmt.Sprint(n), s.Transcript(work.ID, 10)...)

	// Phase 3: another helper instance (same account) posts helper-looking
	// HTML carrying its own outbox marker, then keeps reacting to every new
	// SUT message the way a second helper that mistakes them for user input
	// would (it ACKs them). A loop shows up as the SUT replying round after
	// round.
	checkOtherHelperEcho(s, control.ID, work.ID)
}

func checkOtherHelperEcho(s *scenario, control, work string) {
	s.T.Helper()
	template := ""
	for _, m := range s.SUTMessages(work) {
		if strings.Contains(m.PlainText(), "Request accepted") {
			template = m.Content
			break
		}
	}
	if template == "" {
		template = "<p>🔧 Helper: ⏳ Pi is working. Request accepted.</p>"
		s.Note("no SUT ACK to copy; using a synthetic helper-looking template")
	}
	otherHTML := func(token string, i int) string {
		body := regexp.MustCompile(`<!--\s*pih-outbox:[^>]*-->`).ReplaceAllString(template, "")
		body = strings.TrimSpace(body) + "<p>Now running: " + token + "</p>"
		return body + fmt.Sprintf("<!-- pih-outbox:other-instance-e2e-%d -->", i)
	}
	baseline := len(s.SUTMessages(work))
	callsBefore := len(s.Model.RequestTimes())
	var otherTokens []string
	rounds, responded := 0, 0
	lastSUT := baseline
	for rounds < 6 {
		rounds++
		ot := s.Token(fmt.Sprintf("other%d", rounds))
		otherTokens = append(otherTokens, ot)
		if _, err := s.Graph.PostAsOtherHelper(work, otherHTML(ot, rounds)); err != nil {
			s.T.Fatalf("post other: %v", err)
		}
		pollAfter(s, work)
		if len(s.SUTMessages(work)) <= lastSUT {
			break
		}
		responded++
		// Let the SUT finish its burst, then react to it.
		pollAfter(s, work)
		lastSUT = len(s.SUTMessages(work))
	}
	sutPosts := len(s.SUTMessages(work)) - baseline
	otherCalls := 0
	for _, ot := range otherTokens {
		otherCalls += countPrompts(s, ot)
	}
	transcript := s.Transcript(work, 30)
	s.Check("R-7 no ping-pong with another helper instance", responded <= 1,
		"SUT reacts in at most 1 round (bounded posts)",
		fmt.Sprintf("SUT reacted in %d of %d rounds; %d SUT posts after injection", responded, rounds, sutPosts), transcript...)
	s.Check("R-7 (§8.3a) another instance's marked message never runs Pi", otherCalls == 0,
		"0 Pi calls for other-instance messages",
		fmt.Sprintf("%d Pi calls (total calls %d -> %d)", otherCalls, callsBefore, len(s.Model.RequestTimes())))
	quarantine := len(s.SUTMessagesContaining("", "quarantin"))
	s.Note("SUT messages mentioning quarantine: %d; control chat tail: %v", quarantine, s.Transcript(control, 5))
}
