package scenarios

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// cxp crash/catchup_crash_test.go
func TestCatchUpSurvivesCrashes(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "crash", "CATCHUP-CRASH", harness.Options{
		Guarantees: []string{"R-2", "R-10", "F-MIR-4"}, Budget: 200 * time.Second,
		Title: "two SIGKILLs during the catch-up of 40 local turns: each record once, in order, silent",
		Golden: harness.GoldenOptions{OptionalControl: []harness.OptionalControlNotice{{
			Pattern: catchupNoticePattern(),
			Reason:  "a kill can leave a send outcome unknown; this scenario checks each notice separately",
		}}},
	})
	modelCount(s, 0)
	control := readyControlChat(s)
	path := readyMirror(s)
	awaitLiveMirrorNotices(s, control.ID, "Probe session")
	firstPrompt := "Live question 1 " + s.Token("Livep")
	firstAnswer := "Live answer 1 " + s.Token("Livea")
	local := seedLivePiSession(s, 2, "catchup-live", "", firstPrompt, firstAnswer)
	work := waitMirrorAnswer(s, firstAnswer)
	awaitLiveMirrorNotices(s, control.ID, firstPrompt)
	waitOutboxSettled(s, path)
	s.StopSUT()

	const turns = 20
	live := appendCrashTurns(s, local, "Live", turns, 2)
	downPrompt := "Down question 1 " + s.Token("Downp")
	downAnswer := "Down answer 1 " + s.Token("Downa")
	down := seedLivePiSession(s, 3, "catchup-down", "", downPrompt, downAnswer)
	offline := append([]string{downPrompt, downAnswer}, appendCrashTurns(s, down, "Down", turns-1, 2)...)
	from := s.Graph.LastSeq()
	for _, reached := range [...]int{turns / 3, (2 * turns) / 3} {
		crashAfterCatchupPost(s, work.ID, live[2*reached-1])
	}
	restartedAfter := s.Graph.LastSeq()
	s.StartSUT()
	downChat := waitMirrorAnswer(s, offline[len(offline)-1])
	awaitMessage(s, control.ID, "New local Pi chats")
	waitOutboxSettled(s, path)
	if _, ok := s.WaitPolled(work.ID, restartedAfter, commandLimit); !ok {
		t.FailNow()
	}
	checkCrashHistory(s, work.ID, append([]string{firstPrompt, firstAnswer}, live...))
	checkCrashHistory(s, downChat.ID, offline)
	onceEach(s, control.ID, "one summary", "New local Pi chats")
	checkSilentCatchup(s, control.ID, from)
}

func awaitLiveMirrorNotices(s *scenario, control, prompt string) {
	s.T.Helper()
	topic := "Chat: 💬 " + harness.MachineLabel + " - " + prompt
	s.Require("new-chat and finished notices for "+prompt, commandLimit, func() (bool, string) {
		msgs := s.SUTMessagesContaining(control, topic)
		return len(msgs) == 2, fmt.Sprint(len(msgs))
	})
}

func appendCrashTurns(s *scenario, session localSession, name string, n, start int) []string {
	s.T.Helper()
	records := make([]string, 0, n*2)
	for i := range n {
		prompt := fmt.Sprintf("%s question %d %s", name, i+2, s.Token(name+"p"))
		answer := fmt.Sprintf("%s answer %d %s", name, i+2, s.Token(name+"a"))
		appendPiTurn(s, session.path, start+i*2, prompt, answer)
		records = append(records, prompt, answer)
	}
	return records
}

func checkCrashHistory(s *scenario, chat string, records []string) {
	s.T.Helper()
	onceEach(s, chat, "caught up exactly once", records...)
	s.Check("catch-up keeps source order", inOrder(scenarioChatText(s, chat), records...), "source order", fmt.Sprint(s.Transcript(chat, 18)))
}

func crashAfterCatchupPost(s *scenario, chat, record string) {
	s.T.Helper()
	hold := s.Graph.AddFault(fakegraph.Fault{Name: "catchup-accepted", Kind: fakegraph.FaultAcceptedHold, Method: "POST",
		ChatID: chat, Times: 1, Match: func(r fakegraph.Request) bool { return strings.Contains(r.Body, record) }})
	s.StartSUT()
	s.Require("catch-up record is accepted before the crash", commandLimit, func() (bool, string) {
		return hold.Fired() == 1 && countIn(s, chat, record) == 1, record
	})
	s.CrashSUT()
}

func checkSilentCatchup(s *scenario, control string, from int64) {
	s.T.Helper()
	var loud int
	var invalid []string
	refs := make(map[string]bool)
	pattern := catchupNoticePattern()
	for _, m := range s.Graph.AllMessages() {
		if m.RequestSeq <= from || m.Origin != fakegraph.OriginSUT {
			continue
		}
		text := m.PlainText()
		mentioned := len(m.Mentions) > 0 || strings.Contains(m.Content, "<at ")
		if mentioned && !strings.Contains(text, "New local Pi chats") {
			loud++
		}
		if strings.Contains(text, "Delivery unconfirmed") {
			match := pattern.FindStringSubmatch(harness.NormalizeSpace(text))
			if len(match) != 2 || m.ChatID != control || mentioned || refs[match[1]] {
				invalid = append(invalid, clip(text, 220))
				continue
			}
			refs[match[1]] = true
		}
	}
	s.Check("catch-up is silent", loud == 0 && len(s.Graph.WorkflowCards()) == 0,
		"0 per-record alerts", fmt.Sprintf("mentions=%d cards=%d", loud, len(s.Graph.WorkflowCards())))
	s.Check("ambiguous-send notices are bounded, unique and accurate", len(refs) <= 4 && len(invalid) == 0,
		"at most four valid notices", fmt.Sprintf("%d, invalid: %v", len(refs), invalid))
}

func catchupNoticePattern() *regexp.Regexp {
	return regexp.MustCompile(`^🔧 Helper: Delivery unconfirmed in s00[23] \(message reference ([0-9]+)\)\. The complete message is retained\. Later messages can continue; this message will not be resent automatically\.$`)
}

func TestCatchupUnknownNoticePattern(t *testing.T) {
	valid := "🔧 Helper: Delivery unconfirmed in s002 (message reference 39). The complete message is retained. Later messages can continue; this message will not be resent automatically."
	pattern := catchupNoticePattern()
	if got := pattern.FindStringSubmatch(valid); len(got) != 2 || got[1] != "39" {
		t.Fatalf("valid notice: %q", got)
	}
	for _, invalid := range []string{
		strings.Replace(valid, "s002", "s004", 1),
		strings.Replace(valid, "will not be resent", "will be resent", 1),
		valid + " extra",
	} {
		if pattern.MatchString(invalid) {
			t.Fatalf("accepted unexpected notice: %q", invalid)
		}
	}
}

// cxp entry/catchup_live_test.go
func TestCatchUpOwnerStaysLive(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "CATCHUP-LIVE", harness.Options{
		Guarantees: []string{"N-2", "N-3", "F-MIR-4"}, Budget: 6 * time.Minute,
		NoStart: true, Seam: harness.Seam{ProductionTiming: true},
		Invariants: harness.Invariants{CPUBudget: 30 * time.Second},
		Title:      "the owner's messages are read at the live poll interval while a large catch-up runs",
		Golden: harness.GoldenOptions{
			Masks: []harness.Mask{{
				Pattern: regexp.MustCompile(`\bs0(?:0[1-9]|1[0-7])\b`), Replace: "<new-session-alias>",
				Reason: "catch-up chats and the owner's new chat share the alias counter; their links are checked independently",
			}},
			Floating: []harness.Float{{Text: "New local Pi chats",
				Reason: "the new-chat summary waits until the catch-up has read every session; the owner posts `new` while it still reads, so which comes first depends on the runner's speed"}},
		},
	})
	modelCount(s, 4)
	control, ids := seedStartupChats(s)
	backlog := seedCatchupSessions(s)
	from := s.Graph.LastSeq()
	s.StartSUT()
	pollAfter(s, control.ID)
	s.Require("at least one catch-up record is being posted", commandLimit, func() (bool, string) {
		return countIn(s, "", backlog[0][1]) > 0, "local records pending"
	})
	n := startupChatReads(s, ids, from)
	s.Check("the first live command is sent with startup reads queued", n <= len(ids)/2, "at least half still pending", fmt.Sprint(len(ids)-n))
	checkCatchupLiveWork(s, control)
	waitStartupReads(s, control.ID, ids, from)
	checkCatchupSessions(s, control.ID, backlog)
}

func seedStartupChats(s *scenario) (fakegraph.ChatInfo, map[string]bool) {
	s.T.Helper()
	const chats = 300
	control := s.Graph.SeedChat("19:control@thread.v2", "🏠 Pi Control - e2ehost")
	known := make(map[string]bool, chats)
	for i := range chats {
		chat := fmt.Sprintf("19:chat-l%03d@thread.v2", i)
		s.Graph.SeedChat(chat, "")
		known[chat] = true
	}
	at := s.Opts.Now().Add(-time.Hour)
	withRecoveryStore(s, newEntryFixtureStore(s), func() time.Time { return at }, func(tx *store.Tx) error {
		if err := tx.SetMeta("engine_mirror_initialized", "1"); err != nil {
			return err
		}
		if _, err := tx.CreateConversation(store.NewConversation{Label: "control", Kind: store.KindControl, Channel: "teams", ExtChatID: control.ID}); err != nil {
			return err
		}
		for i := range chats {
			label, chat := fmt.Sprintf("s%03d", 100+i), fmt.Sprintf("19:chat-l%03d@thread.v2", i)
			conv, err := bindExistingWorkChat(tx, label, chat, s.Env.WorkRoot)
			if err != nil {
				return err
			}
			if _, err := tx.AdmitWindow(store.ChatStreamKey("teams", chat), conv, nil, at.Format(time.RFC3339Nano)); err != nil {
				return err
			}
		}
		return nil
	})
	return control, known
}

func waitStartupReads(s *scenario, control string, ids map[string]bool, from int64) {
	s.T.Helper()
	s.Require("every synthetic chat reads its startup cursor", 5*time.Minute, func() (bool, string) {
		got := startupChatReads(s, ids, from)
		return got == len(ids), fmt.Sprint(got)
	})
	reads := s.Graph.Requests(fakegraph.RequestFilter{ChatID: control, Route: "GET /chats/{chat}/messages", Since: from, OnlyOK: true})
	var gap time.Duration
	for i := 1; i < len(reads); i++ {
		gap = max(gap, reads[i].At.Sub(reads[i-1].At))
	}
	if len(reads) > 0 {
		gap = max(gap, s.Opts.Now().Sub(reads[len(reads)-1].At))
	}
	s.Check("control chat keeps its poll budget during startup reads", len(reads) > 1 && gap <= 7*time.Second, "multiple reads with gaps <= 7s", gap.String())
}

func startupChatReads(s *scenario, ids map[string]bool, from int64) int {
	read := make(map[string]bool, len(ids))
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Since: from, Method: "GET", OnlyOK: true}) {
		if r.Route == "GET /chats/{chat}/messages" && ids[r.ChatID] {
			read[r.ChatID] = true
		}
	}
	return len(read)
}

func seedCatchupSessions(s *scenario) [][]string {
	s.T.Helper()
	const sessions, turns = 16, 3
	backlog := make([][]string, sessions)
	for i := range backlog {
		for j := range turns {
			backlog[i] = append(backlog[i], fmt.Sprintf("Backlog prompt backlog-p-%02d-%d", i, j), fmt.Sprintf("Backlog answer backlog-a-%02d-%d", i, j))
		}
		at := s.Opts.Now().Add(-time.Duration(i+1) * time.Minute)
		local := seedLocalSession(s, i+1, s.Env.WorkDir(s.T, fmt.Sprintf("backlog%02d", i%4)), at, backlog[i]...)
		last := at.Add(time.Duration(len(backlog[i])-1) * time.Second)
		testOK(s.T, os.Chtimes(local.path, last, last))
	}
	return backlog
}

func checkCatchupLiveWork(s *scenario, control fakegraph.ChatInfo) {
	s.T.Helper()
	before := knownChats(s)
	dir := s.Env.WorkDir(s.T, "live")
	command := post(s, control.ID, "new "+dir)
	checkCatchupRead(s, control.ID, command.Created, 7*time.Second)
	var work fakegraph.ChatInfo
	s.Require("live work chat is ready during catch-up", commandLimit, func() (bool, string) {
		for _, c := range s.Graph.Chats() {
			if !before[c.ID] && countIn(s, c.ID, "Work chat is ready") > 0 {
				work = c
				return true, c.ID
			}
		}
		return false, "live work chat pending"
	})
	const turns = 4
	for i := range turns {
		tokenName, prompt := fmt.Sprintf("followup%d", i), fmt.Sprintf("Follow-up %d", i)
		limit := 3 * time.Second
		if i == 0 {
			tokenName, prompt, limit = "first", "Live task", 7*time.Second
		}
		token := s.Token(tokenName)
		enqueue(s, fakemodel.Text(answerFor(token)))
		msg := post(s, work.ID, prompt+" "+token)
		checkCatchupRead(s, work.ID, msg.Created, limit)
		awaitMessage(s, work.ID, answerFor(token))
		awaitMessage(s, control.ID, token)
	}
}

func checkCatchupRead(s *scenario, chat string, sent time.Time, budget time.Duration) {
	s.T.Helper()
	var delay time.Duration
	s.Require("owner message is read during catch-up", commandLimit, func() (bool, string) {
		for _, r := range s.Graph.Requests(fakegraph.RequestFilter{ChatID: chat, Method: "GET", OnlyOK: true, Route: "GET /chats/{chat}/messages"}) {
			if !r.At.Before(sent) {
				delay = r.At.Sub(sent)
				return true, delay.String()
			}
		}
		return false, "read pending"
	})
	s.Check("live read meets its tier budget", delay <= budget, budget.String(), delay.String())
}

func checkCatchupSessions(s *scenario, control string, backlog [][]string) {
	s.T.Helper()
	seen := map[string]bool{}
	links := make(map[string]string, len(backlog))
	for _, texts := range backlog {
		chat := waitMirrorAnswer(s, texts[len(texts)-1])
		s.Check("each catch-up session has a unique chat", !seen[chat.ID], "unique chat", chat.ID)
		seen[chat.ID] = true
		links[texts[0]] = chat.ID
		s.Check("catch-up chat title names its first prompt", strings.Contains(chat.Topic, texts[0]), texts[0], chat.Topic)
		for _, text := range texts {
			count := 0
			for _, message := range s.SUTMessagesContaining("", text) {
				if message.ChatID == chat.ID {
					count += strings.Count(message.PlainText(), text)
				} else if message.ChatID != control || !strings.Contains(message.PlainText(), "New local Pi chats") {
					s.T.Errorf("catch-up record %q appeared in another chat %s", text, message.ChatID)
				}
			}
			s.Check("catch-up: "+text, count == 1, "1", fmt.Sprint(count))
		}
	}
	awaitMessage(s, control, "New local Pi chats")
	checkCatchupSummary(s, control, links)
}

func checkCatchupSummary(s *scenario, control string, links map[string]string) {
	s.T.Helper()
	const maxSummaryItems = 17 // 16 entries, plus one to detect unexpected entries.
	items := regexp.MustCompile(`(?s)<li\b[^>]*>(.*?)</li>`)
	alias := regexp.MustCompile(`<strong>([^<]+)</strong>`)
	var summaries strings.Builder
	for _, m := range s.SUTMessagesContaining(control, "New local Pi chats") {
		summaries.WriteString(m.Content)
	}
	entries := items.FindAllString(summaries.String(), maxSummaryItems)
	s.Check("catch-up summary lists each session once", len(entries) == len(links), fmt.Sprint(len(links)), fmt.Sprint(len(entries)))
	aliases := map[string]bool{}
	for prompt, chat := range links {
		found := 0
		for _, entry := range entries {
			if strings.Contains(entry, prompt) && strings.Contains(entry, `href="https://teams.microsoft.com/l/chat/`+url.QueryEscape(chat)+"/0?") {
				name := alias.FindStringSubmatch(entry)
				if len(name) == 2 && !aliases[name[1]] {
					aliases[name[1]] = true
					found++
				}
			}
		}
		s.Check("catch-up summary links to its session: "+prompt, found == 1, "one link with a unique alias", fmt.Sprint(found))
	}
}

func scenarioChatText(s *scenario, chat string) string {
	var all strings.Builder
	for _, m := range s.SUTMessages(chat) {
		all.WriteString(m.PlainText())
		all.WriteByte('\n')
	}
	return all.String()
}
