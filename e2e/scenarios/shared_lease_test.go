package scenarios

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp sharedhome/takeover_test.go
func TestSimultaneousStartOneOwner(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "TAKEOVER-SIMULTANEOUS", harness.Options{
		Guarantees: []string{"F-XM-1", "R-1"},
		Title:      "shared home: two hosts' services start at once; exactly one serves, the other stands by without Graph traffic",
		Budget:     90 * time.Second, Seam: sharedLeaseSeam("host-a"), NoStart: true,
	})
	modelCount(s, 1)
	b := sharedPeer(s, "B", "host-b")
	started := make(chan error, 1)
	go func() { started <- b.Start(s.Ctx()) }()
	s.StartSUT()
	testOK(t, <-started)
	control := readyControlChat(s)
	waitLeaseReport(s, s.SUT)
	waitLeaseReport(s, b)
	aOwner, bOwner := servesTeams(s.SUT), servesTeams(b)
	s.Check("exactly one host serves", aOwner != bOwner && s.SUT.Running() && b.Running(),
		"one serving, both running", fmt.Sprintf("A owner=%v, B owner=%v", aOwner, bOwner))
	standby := b
	if bOwner {
		standby = s.SUT
	}
	assertPeerQuiet(s, standby, 0)
	work, _ := newWorkChat(s, control, "simultaneous")
	held := s.Token("held")
	answerPrompt(s, work.ID, "One owner answers "+held, held)
	awaitMessage(s, control.ID, held)
	assertSingleFinal(s, work.ID, held)
	checkTakeoverNotices(s, control.ID, "")
}

// cxp sharedhome/takeover_test.go
func TestSameHostSecondHelper(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "TAKEOVER-SAME-HOST", harness.Options{
		Guarantees: []string{"F-XM-1", "R-1", "R-13"},
		Title:      "one host, two helpers: a foreground start exits at once, a service-run one stands by and takes over in place without waiting when the owner stops",
		Budget:     90 * time.Second, Seam: sharedLeaseSeam("host-a"),
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "samehost")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Owner answers "+first, first)
	awaitMessage(s, control.ID, first)
	foreground := sharedPeer(s, "F", "host-a")
	testOK(t, foreground.Start(s.Ctx()))
	waitLeaseReport(s, foreground)
	assertPeerQuiet(s, foreground, 0)
	testOK(t, foreground.Stop(s.Ctx()))

	b := sharedPeer(s, "B", "host-a")
	testOK(t, b.Start(s.Ctx()))
	waitLeaseReport(s, b)
	assertPeerQuiet(s, b, 0)
	s.StopSUT()
	held := s.Token("held")
	answerByPeer(s, b, work.ID, "After the owner stopped "+held, held)
	checkTakeoverNotices(s, control.ID, "")
}

// cxp sharedhome/takeover_test.go
func TestLeftoverLeaseAtColdStart(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "TAKEOVER-LEFTOVER", harness.Options{
		Guarantees: []string{"F-XM-1", "R-1", "R-13"},
		Title:      "shared home: a killed owner's lease does not block: a restart on its host serves at once, a start on another host takes over after the stale bound",
		Budget:     120 * time.Second, Seam: sharedLeaseSeam("host-a"),
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "leftover")
	first := s.Token("first")
	prompt := "Owner A answers " + first
	answerPrompt(s, work.ID, prompt, first)
	awaitMessage(s, control.ID, first)
	waitPersistedWorkTitle(s, work.ID, expectWorkTopic(s, work.ID, prompt))
	s.CrashSUT()
	s.StartSUT()
	waitLeaseReport(s, s.SUT)
	s.Check("same-host restart serves without taking over a remote lease", servesTeams(s.SUT), "owner", s.SUT.Output())
	again := s.Token("again")
	answerPrompt(s, work.ID, "After the restart "+again, again)
	awaitMessage(s, control.ID, again)
	s.CrashSUT()

	b := sharedPeer(s, "B", "host-b")
	testOK(t, b.Start(s.Ctx()))
	waitLeaseReport(s, b)
	assertPeerQuiet(s, b, 0)
	held := s.Token("held")
	answerByPeer(s, b, work.ID, "After A was killed again "+held, held)
	awaitMessage(s, control.ID, held)
	checkTakeoverNotices(s, control.ID, "host-b")
}

func waitPersistedWorkTitle(s *scenario, chat, title string) {
	s.T.Helper()
	address := url.URL{Scheme: "file", Path: entryStore(s), RawQuery: "mode=ro&_pragma=busy_timeout(1000)"}
	db, err := sql.Open("sqlite", address.String())
	testOK(s.T, err)
	defer func() { testOK(s.T, db.Close()) }()
	s.Require("work title is committed before killing the helper", commandLimit, func() (bool, string) {
		ctx, cancel := context.WithTimeout(s.T.Context(), time.Second)
		defer cancel()
		var got string
		if err := db.QueryRowContext(ctx, `SELECT title FROM conversations WHERE ext_chat_id = ?`, chat).Scan(&got); err != nil {
			return false, err.Error()
		}
		return got == title, got
	})
}

// cxp sharedhome/kill_switch_test.go
func TestKillSwitchFile(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "KILL-SWITCH", harness.Options{
		Guarantees: []string{"F-XM-4", "F-XM-1", "R-1"},
		Title:      "DISABLED next to the store stops the running helper, refuses a start with no Graph traffic; removing it resumes and answers the held prompt once",
		Budget:     120 * time.Second, Seam: stopSeam(),
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "killswitch")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Before the kill switch "+first, first)
	awaitMessage(s, control.ID, first)
	path := filepath.Join(filepath.Dir(entryStore(s)), "DISABLED")
	testOK(t, os.WriteFile(path, nil, 0o600))
	waitTeamsDisabled(s)

	s.StopSUT()
	s.StartSUT()
	waitTeamsDisabled(s)
	from := s.Graph.LastSeq()
	held := s.Token("held")
	post(s, work.ID, "While disabled "+held)
	assertPeerQuiet(s, s.SUT, from)
	s.Check("a prompt sent while disabled does not run", countPrompts(s, held) == 0, "0 turns", fmt.Sprint(countPrompts(s, held)))
	enqueue(s, fakemodel.Text(answerFor(held)))
	testOK(t, os.Remove(path))
	checkModelPrompt(s, 2, held)
	awaitMessage(s, work.ID, answerFor(held))
	assertSingleFinal(s, work.ID, held)
}

func sharedLeaseSeam(host string) harness.Seam {
	return harness.Seam{Hostname: host, Knobs: map[string]string{"Heartbeat": "500ms", "Takeover": "3s"}}
}

func sharedPeer(s *scenario, name, host string) harness.SUT {
	return s.NewPeer(name, harness.PeerOptions{Seam: sharedLeaseSeam(host)})
}

func servesTeams(p harness.SUT) bool {
	return strings.Contains(p.Output(), "Teams lease: owner")
}

func waitLeaseReport(s *scenario, p harness.SUT) {
	s.T.Helper()
	s.Require("lease decision for "+p.Instance(), startupLimit, func() (bool, string) {
		out := p.Output()
		return strings.Contains(out, "Teams lease:"), clip(out, 500)
	})
}

func assertPeerQuiet(s *scenario, p harness.SUT, from int64) {
	s.T.Helper()
	reqs := s.Graph.Requests(fakegraph.RequestFilter{Instance: p.Instance(), Since: from})
	s.Check(p.Instance()+" sends no Graph requests while on standby", len(reqs) == 0, "0 requests", fmt.Sprint(len(reqs)))
}

func answerByPeer(s *scenario, p harness.SUT, chat, prompt, tok string) {
	s.T.Helper()
	answerPrompt(s, chat, prompt, tok)
	posts := s.SUTMessagesContaining(chat, answerFor(tok))
	s.Check("the successor answers the waiting prompt once", len(posts) == 1 && posts[0].Instance == p.Instance(),
		"one answer from "+p.Instance(), fmt.Sprint(posts))
}

func assertSingleFinal(s *scenario, chat, tok string) {
	s.T.Helper()
	posts := s.SUTMessagesContaining(chat, answerFor(tok))
	s.Check("one final for "+tok, len(posts) == 1, "1 final", fmt.Sprint(len(posts)))
}

func checkTakeoverNotices(s *scenario, control, host string) {
	s.T.Helper()
	notices := s.SUTMessagesContaining(control, "The helper now runs on")
	if host == "" {
		s.Check("no takeover notice", len(notices) == 0, "0 notices", fmt.Sprint(notices))
		return
	}
	s.Check("one takeover notice names the successor", len(notices) == 1 && strings.Contains(notices[0].PlainText(), host),
		"one notice naming "+host, fmt.Sprint(notices))
}
