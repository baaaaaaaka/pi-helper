package scenarios

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const breakerNotice = "Paused auto-start"
const echoCount = 3

// cxp lifecycle/breaker_test.go
func TestSelfEchoBreaker(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "lifecycle", "BREAKER", harness.Options{
		Guarantees: []string{"F-WRK-14", "R-7", "R-11", "R-22", "R-4"}, Budget: 150 * time.Second,
		Title:  "3 marker-less helper echoes in 60 s: pause auto-start only, running turn survives, one notice, survives restart, `helper unpause` lifts it",
		Golden: harness.GoldenOptions{FinishedNotices: "the s002 burst finishes concurrently with the s001 pause notice in the control chat"},
	})
	modelCount(s, 5)
	running := s.Token("running")
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "breaker")
	burst, _ := newWorkChat(s, control, "burst")
	checkGenuineBurst(s, burst.ID)
	final := "Final of the running turn " + running
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text(final))
	post(s, work.ID, "Long task "+running)
	awaitBarrier(s, gate)
	if !waitPromptConfirmation(s, work.ID, "Request accepted", commandLimit) {
		t.FailNow()
	}
	posts := s.SUTMessages(work.ID)
	for _, receipt := range promptConfirmations(s, work.ID, "Request accepted") {
		if _, body, ok := strings.Cut(receipt.Content, "<hr/>"); receipt.Origin == fakegraph.OriginUser && ok {
			receipt.Content = body
			posts = append(posts, receipt)
		}
	}
	sendHelperEchoes(s, work.ID, posts)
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

func sendHelperEchoes(s *scenario, chat string, posts []fakegraph.Message) {
	s.T.Helper()
	marker := regexp.MustCompile("<!--.*?-->")
	var messages []string
	for _, m := range posts {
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
	lead := "Prompt while paused "
	if suffix == "afterrestart" {
		lead = "Prompt after restart "
	}
	post(s, chat, lead+token)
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
		NoStart: true,
		Title:   "first start after a gap: the old helper's last posts and the prompts queued meanwhile pause no chat; every prompt answered once; a live loop still trips",
		Golden:  harness.GoldenOptions{FinishedNotices: "the two work chats answer their queued prompts concurrently"},
	})
	modelCount(s, backlogChatCount*backlogPrompts+1)
	control, work, queued := seedBreakerBacklog(s)
	gates := scriptBacklogAnswers(s, queued)
	for _, gate := range gates {
		defer gate.Release()
	}
	s.StartSUT()
	for _, gate := range gates {
		awaitBarrier(s, gate)
	}
	for _, gate := range gates {
		gate.Release()
	}
	for i, chat := range work {
		for _, token := range queued[i] {
			awaitMessage(s, chat, answerFor(token))
			assertSingleFinal(s, chat, token)
		}
		checkModelOrder(s, queued[i][:])
		s.Check("the backlog does not trip this chat's breaker", countIn(s, chat, breakerNotice) == 0, "0", lastSUT(s, chat))
	}
	s.Check("the backlog does not trip the control breaker", countIn(s, control, breakerNotice) == 0, "0", lastSUT(s, control))
	sendBacklogEchoes(s, work[0])
	checkBreakerNotices(s, control, work[0])
	holdPausedPrompt(s, work[0], "held")
	next := s.Token("other")
	answerPrompt(s, work[1], "Prompt in the other chat "+next, next)
	assertSingleFinal(s, work[1], next)
	s.Check("the other chat remains unpaused", countIn(s, work[1], breakerNotice) == 0, "0", lastSUT(s, work[1]))
}

const backlogChatCount = 2
const backlogPrompts = 4

func seedBreakerBacklog(s *scenario) (string, [backlogChatCount]string, [backlogChatCount][backlogPrompts]string) {
	s.T.Helper()
	control := s.Graph.SeedChat("19:control@thread.v2", "🏠 Pi Control - e2ehost").ID
	chats := [backlogChatCount]string{"19:chat-b1@thread.v2", "19:chat-b2@thread.v2"}
	labels := [backlogChatCount]string{"s201", "s202"}
	stopped := s.Opts.Now().Add(-10 * time.Minute).Truncate(time.Second)
	cursor := stopped.Add(-time.Minute)
	var dirs [backlogChatCount]string
	var posts [backlogChatCount + 1][echoCount]string
	for i, chat := range chats {
		s.Graph.SeedChat(chat, "")
		dirs[i] = s.Env.WorkDir(s.T, "backlog-"+labels[i])
		posts[i] = seedPreviousHelperPosts(s, chat, i, stopped)
	}
	posts[backlogChatCount] = seedPreviousHelperPosts(s, control, backlogChatCount, stopped)
	queued := seedQueuedBacklog(s, chats, stopped)
	withRecoveryStore(s, newEntryFixtureStore(s), func() time.Time { return cursor }, func(tx *store.Tx) error {
		ctl, err := tx.CreateConversation(store.NewConversation{Label: "control", Kind: store.KindControl, Channel: "teams", ExtChatID: control})
		if err != nil {
			return err
		}
		if err := recordPreviousHelperPosts(tx, ctl, control, cursor, posts[backlogChatCount]); err != nil {
			return err
		}
		for i, chat := range chats {
			conv, err := bindExistingWorkChat(tx, labels[i], chat, dirs[i])
			if err != nil {
				return err
			}
			if err := recordPreviousHelperPosts(tx, conv, chat, cursor, posts[i]); err != nil {
				return err
			}
		}
		return nil
	})
	return control, chats, queued
}

func seedPreviousHelperPosts(s *scenario, chat string, index int, stopped time.Time) [echoCount]string {
	s.T.Helper()
	bodies := [echoCount]string{
		"<p><strong>🔧 Helper:</strong> ⏳ Pi is working. Request accepted.</p>",
		"<p><strong>🤖 ✅ Pi answer:</strong></p><p>the old helper's last answer</p><p><strong>🔧 Helper:</strong> ✅ Pi finished responding.</p>",
		"<p><strong>🔧 Helper:</strong> ▶️ Pi is starting this queued request.</p>",
	}
	if index == backlogChatCount {
		for i, label := range [echoCount]string{"b1", "b2", "b1"} {
			bodies[i] = "<p><strong>🔧 Helper:</strong> ✅ Pi finished. Chat: " + label + "</p>"
		}
	}
	var ids [echoCount]string
	for i, body := range bodies {
		at := stopped.Add(-50*time.Second + time.Duration(index)*100*time.Millisecond + time.Duration(i)*3*time.Second)
		id := fmt.Sprint(at.UnixMilli())
		marked := body + fmt.Sprintf("<!-- pih-outbox:outbox:old-%d-%d -->", index, i)
		testOK(s.T, s.Graph.SeedMessage(chat, id, at, marked))
		ids[i] = id
	}
	return ids
}

func recordPreviousHelperPosts(tx *store.Tx, conv int64, chat string, at time.Time, ids [echoCount]string) error {
	if _, err := tx.AdmitWindow(store.ChatStreamKey("teams", chat), conv, nil, at.Format(time.RFC3339Nano)); err != nil {
		return err
	}
	var messages [echoCount]store.OutMsg
	for i, id := range ids {
		messages[i] = store.OutMsg{DeliveryKey: "previous:" + id, Kind: store.OutNotice, Body: "previous helper output"}
	}
	if _, err := tx.Enqueue(conv, messages[:]); err != nil {
		return err
	}
	rows, err := tx.PendingOutbox(conv)
	if err != nil {
		return err
	}
	if len(rows) != len(ids) {
		return fmt.Errorf("previous outbox for %s contains %d posts, expected %d", chat, len(rows), len(ids))
	}
	for i, row := range rows {
		if _, err := tx.BeginSend(row.ID); err != nil {
			return err
		}
		if err := tx.MarkSent(row.ID, ids[i]); err != nil {
			return err
		}
	}
	return nil
}

func seedQueuedBacklog(s *scenario, chats [backlogChatCount]string, stopped time.Time) [backlogChatCount][backlogPrompts]string {
	s.T.Helper()
	var queued [backlogChatCount][backlogPrompts]string
	for k := range backlogPrompts {
		for i, chat := range chats {
			token := s.Token(fmt.Sprintf("q%d%d", i+1, k+1))
			queued[i][k] = token
			at := stopped.Add(time.Duration(backlogChatCount*k+i+1) * 30 * time.Second)
			prompt := fmt.Sprintf("helper queue Queued while down %d %s", k+1, token)
			testOK(s.T, s.Graph.SeedMessage(chat, fmt.Sprint(at.UnixMilli()), at, "<p>"+html.EscapeString(prompt)+"</p>"))
		}
	}
	return queued
}

func scriptBacklogAnswers(s *scenario, tokens [backlogChatCount][backlogPrompts]string) [backlogChatCount]*fakemodel.Barrier {
	s.T.Helper()
	var gates [backlogChatCount]*fakemodel.Barrier
	for i, chatTokens := range tokens {
		gates[i] = fakemodel.NewBarrier()
		for k, token := range chatTokens {
			steps := []fakemodel.Step{fakemodel.Text(answerFor(token))}
			if k == 0 {
				steps = append([]fakemodel.Step{gates[i]}, steps...)
			}
			testOK(s.T, s.Model.Enqueue(fakemodel.Reply{PromptToken: token, Steps: steps}))
		}
	}
	return gates
}

func sendBacklogEchoes(s *scenario, chat string) {
	s.T.Helper()
	marker := regexp.MustCompile("<!--.*?-->")
	msgs := s.SUTMessagesContaining(chat, "Pi answer")
	if len(msgs) != backlogPrompts {
		s.T.Fatalf("expected %d work answers before echoing, got %d", backlogPrompts, len(msgs))
	}
	for _, msg := range msgs[len(msgs)-echoCount:] {
		_, err := s.Graph.PostAsOtherHelper(chat, marker.ReplaceAllString(msg.Content, ""))
		testOK(s.T, err)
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
		Title: "parked chat: no Graph reads; `r` wakes it and runs the parked prompt once; local TUI update reactivates it",
		// The three work chats each start a real Pi host.
		Invariants: harness.Invariants{GenerationCPUBudgets: []time.Duration{7 * time.Second}},
		Golden:     harness.GoldenOptions{FinishedNotices: "several chats finish close together"},
	})
	modelCount(s, 6)
	control := readyControlChat(s)
	waitMirrorReady(s)
	a := warmParkChat(s, control, "park-a", "warma")
	b := warmParkChat(s, control, "park-b", "warmb")
	c := warmParkChat(s, control, "park-c", "warmc")
	aID, bID := sessionID(s, a), sessionID(s, b)
	expectCommand(s, a, "helper park", "Parked "+aID)
	expectCommand(s, b, "helper park", "Parked "+bID)
	aToken, bToken := s.Token("whileparked"), s.Token("whileparkedb")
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

func warmParkChat(s *scenario, control fakegraph.ChatInfo, dir, label string) string {
	s.T.Helper()
	chat, _ := newWorkChat(s, control, dir)
	token := s.Token(label)
	answerPrompt(s, chat.ID, "First task "+token, token)
	awaitMessage(s, control.ID, token)
	return chat.ID
}

func checkLocalParkWake(s *scenario, active, parked, held string) {
	s.T.Helper()
	for _, chat := range [...]string{parked, active} {
		path := nativeWorkPath(s, chat)
		if chat == parked {
			enqueue(s, fakemodel.Text(answerFor(held)))
		}
		prompt := "Continued in the TUI " + s.Token("tuiprompt")
		answer := "Local answer " + s.Token("tuianswer")
		appendToPiLeaf(s, path, prompt, answer)
		awaitMessage(s, chat, answer)
	}
	awaitMessage(s, parked, answerFor(held))
	assertSingleFinal(s, parked, held)
	next := s.Token("afterlocal")
	answerPrompt(s, parked, "Follow-up after the local work "+next, next)
}
