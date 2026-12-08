package scenarios

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const breakerNotice = "Paused auto-start"
const echoCount = 3

// cxp lifecycle/breaker_test.go
func TestSelfEchoBreaker(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "lifecycle", "BREAKER", harness.Options{
		Guarantees: []string{"F-WRK-14", "R-7", "R-11", "R-22", "R-4"}, Budget: 150 * time.Second,
		Title: "three echoes pause one chat, allow the running turn to finish and require manual unpause after restart",
	})
	modelCount(s, 5)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "breaker")
	burst, _ := newWorkChat(s, control, "burst")
	checkGenuineBurst(s, burst.ID)
	running := s.Token("running")
	final := "Final of the running turn " + running
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text(final))
	post(s, work.ID, "Long task "+running)
	awaitBarrier(s, gate)
	if !waitPromptConfirmation(s, work.ID, "Request accepted", commandLimit) {
		t.FailNow()
	}
	sendHelperEchoes(s, work.ID)
	checkBreakerNotices(s, control.ID, work.ID)
	s.Check("the breaker does not interrupt the running turn", s.Model.InFlight() == 1, "1 model request streaming", fmt.Sprint(s.Model.InFlight()))
	held := holdPausedPrompt(s, work.ID, "held")
	gate.Release()
	awaitMessage(s, work.ID, final)
	awaitMessage(s, control.ID, running)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	s.StartSUT()
	afterRestart := holdPausedPrompt(s, work.ID, "afterrestart")
	resumeBreaker(s, work.ID)
	s.Check("held work is never replayed on unpause", countPrompts(s, held)+countPrompts(s, afterRestart) == 0, "0 requests", s.OutputTail(500))
	checkBreakerNotices(s, control.ID, work.ID)
}

func checkGenuineBurst(s *scenario, chat string) {
	s.T.Helper()
	var tokens [echoCount]string
	for i := range tokens {
		token := s.Token(fmt.Sprintf("burst%d", i))
		tokens[i] = token
		enqueue(s, fakemodel.Text(answerFor(token)))
		post(s, chat, fmt.Sprintf("helper queue Quick question %d %s", i, token))
	}
	for _, token := range tokens {
		awaitMessage(s, chat, answerFor(token))
		assertSingleFinal(s, chat, token)
	}
	s.Check("three genuine prompts do not trip the breaker", countIn(s, chat, breakerNotice) == 0, "0 breaker notices", lastSUT(s, chat))
}

func sendHelperEchoes(s *scenario, chat string) {
	s.T.Helper()
	marker := regexp.MustCompile("<!--.*?-->")
	var messages []string
	for _, m := range s.SUTMessages(chat) {
		if strings.Contains(m.Content, "Helper") {
			messages = append(messages, m.Content)
		}
	}
	if len(messages) == 0 {
		s.T.Fatal("no helper message to echo")
	}
	for i := 0; i < echoCount; i++ {
		_, err := s.Graph.PostAsOtherHelper(chat, marker.ReplaceAllString(messages[len(messages)-1-i%len(messages)], ""))
		testOK(s.T, err)
	}
}

func checkBreakerNotices(s *scenario, control, work string) {
	s.T.Helper()
	awaitMessage(s, work, breakerNotice)
	awaitMessage(s, control, breakerNotice)
	onceEach(s, work, "work chat", breakerNotice)
	onceEach(s, control, "control chat", breakerNotice)
}

func holdPausedPrompt(s *scenario, chat, suffix string) string {
	s.T.Helper()
	token := s.Token(suffix)
	post(s, chat, "Prompt while paused "+token)
	pollAfter(s, chat)
	s.Check("paused chat still reads without running "+suffix, countPrompts(s, token) == 0, "0 model calls", fmt.Sprint(countPrompts(s, token)))
	return token
}

func resumeBreaker(s *scenario, chat string) {
	s.T.Helper()
	expectCommand(s, chat, "helper unpause", "resumed")
	token := s.Token("afterunpause")
	answerPrompt(s, chat, "Prompt after unpause "+token, token)
	assertSingleFinal(s, chat, token)
}

// cxp entry/breaker_backlog_test.go
func TestBreakerIgnoresBacklogAfterGap(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "BREAKER-BACKLOG", harness.Options{
		Guarantees: []string{"F-WRK-14", "R-1", "R-7", "R-11"}, Budget: 150 * time.Second,
		Title: "restart ignores old marked helper posts, drains eight queued prompts, and still trips on live echoes",
	})
	const chats, perChat = 2, 4
	modelCount(s, chats+chats*perChat+1)
	control := readyControlChat(s)
	var work [chats]string
	for i := range work {
		work[i] = warmOwner(s, control, fmt.Sprintf("backlog-%d", i))
	}
	s.StopSUT()
	seedMarkedBacklog(s, append(work[:], control.ID))
	var queued [chats][perChat]string
	for i, chat := range work {
		for k := range queued[i] {
			token := s.Token(fmt.Sprintf("backlog%d-%d", i, k))
			queued[i][k] = token
			post(s, chat, "helper queue Queued during stop "+token)
		}
	}
	// The chats can be interleaved. Verify request identity and ordering separately.
	for range chats * perChat {
		enqueue(s, fakemodel.Text("Backlog answer"))
	}
	s.StartSUT()
	for i, chat := range work {
		tokens := queued[i][:]
		s.Require("all queued prompts for "+chat+" run exactly once", commandLimit, func() (bool, string) {
			for _, token := range tokens {
				if countPrompts(s, token) != 1 {
					return false, token
				}
			}
			return countIn(s, chat, "Backlog answer") == perChat, lastSUT(s, chat)
		})
		checkModelOrder(s, tokens)
		s.Check("the backlog does not trip this chat's breaker", countIn(s, chat, breakerNotice) == 0, "0", lastSUT(s, chat))
	}
	sendHelperEchoes(s, work[0])
	checkBreakerNotices(s, control.ID, work[0])
	holdPausedPrompt(s, work[0], "held")
	next := s.Token("other")
	answerPrompt(s, work[1], "Other chat keeps working "+next, next)
	s.Check("the other chat remains unpaused", countIn(s, work[1], breakerNotice) == 0, "0", lastSUT(s, work[1]))
}

func seedMarkedBacklog(s *scenario, chats []string) {
	s.T.Helper()
	for _, chat := range chats {
		messages := s.SUTMessages(chat)
		if len(messages) == 0 {
			s.T.Fatalf("no helper messages in %s", chat)
		}
		for i := 0; i < echoCount; i++ {
			m := messages[len(messages)-1-i%len(messages)]
			_, err := s.Graph.PostAsOtherHelper(chat, m.Content)
			testOK(s.T, err)
		}
	}
}

func checkModelOrder(s *scenario, want []string) {
	s.T.Helper()
	seen := 0
	for seq := 1; seq <= len(s.Model.RequestTimes()); seq++ {
		prompt := modelPrompt(s, modelRequest(s, seq))
		for i, token := range want {
			if strings.Contains(prompt, token) {
				s.Check("queued prompt order", i == seen, fmt.Sprint(seen), fmt.Sprint(i))
				seen++
			}
		}
	}
	s.Check("all queued prompts accounted for", seen == len(want), fmt.Sprint(len(want)), fmt.Sprint(seen))
}

// cxp lifecycle/parked_test.go
func TestParkedChat_NoPollingAndWake(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "lifecycle", "PARK", harness.Options{
		Guarantees: []string{"F-MIR-2", "R-22"}, Budget: 150 * time.Second,
		Title: "parked chats get no reads until a control command or local Pi activity wakes them",
	})
	modelCount(s, 6)
	control := readyControlChat(s)
	waitMirrorReady(s)
	a := warmOwner(s, control, "park-a")
	b := warmOwner(s, control, "park-b")
	c := warmOwner(s, control, "park-c")
	aID, bID := sessionID(s, a), sessionID(s, b)
	expectCommand(s, control.ID, "park "+aID, "Parked "+aID)
	expectCommand(s, control.ID, "park "+bID, "Parked "+bID)
	aToken, bToken := s.Token("heldA"), s.Token("heldB")
	from := s.Graph.LastSeq()
	post(s, a, "Typed while parked "+aToken)
	post(s, b, "Typed while parked "+bToken)
	pollAfter(s, control.ID)
	pollAfter(s, c)
	for _, chat := range [...]string{a, b} {
		reads := s.Graph.Requests(fakegraph.RequestFilter{Since: from, ChatID: chat, Method: "GET"})
		s.Check("parked chat gets no Graph reads", len(reads) == 0, "0", fmt.Sprint(reads))
	}
	s.Check("parked prompts remain pending", countPrompts(s, aToken)+countPrompts(s, bToken) == 0, "0 calls", s.OutputTail(440))
	enqueue(s, fakemodel.Text(answerFor(aToken)))
	expectCommand(s, control.ID, "r "+aID, "Resumed "+aID)
	awaitMessage(s, a, answerFor(aToken))
	assertSingleFinal(s, a, aToken)
	onceEach(s, control.ID, "control wake", "Resumed "+aID)
	checkLocalParkWake(s, c, b, bToken)
}

func checkLocalParkWake(s *scenario, active, parked, held string) {
	s.T.Helper()
	for _, chat := range [...]string{active, parked} {
		path := nativeWorkPath(s, chat)
		if chat == parked {
			enqueue(s, fakemodel.Text(answerFor(held)))
		}
		answer := "Local answer " + s.Token("tuifinal")
		appendToPiLeaf(s, path, "Local TUI task", answer)
		awaitMessage(s, chat, answer)
	}
	awaitMessage(s, parked, answerFor(held))
	assertSingleFinal(s, parked, held)
	next := s.Token("after")
	answerPrompt(s, parked, "Follow-up after local work "+next, next)
}
