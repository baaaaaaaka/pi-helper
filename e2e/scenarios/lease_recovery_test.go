package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
)

const takeoverNoticeText = "The helper now runs on"
const leaseScenarioLimit = 90 * time.Second

// cxp sharedhome/takeover_test.go
func TestOwnerThawedBeforeStaleKeepsTheState(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "TAKEOVER-THAW-EARLY", harness.Options{
		Guarantees: []string{"F-XM-1", "R-1"}, Budget: leaseScenarioLimit,
		Seam:  harness.Seam{Hostname: "host-a", Knobs: map[string]string{"Takeover": "30s"}},
		Title: "shared home: an owner that hangs for less than the stale bound keeps the state; the standby never takes over",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "thaw")
	b := startStandby(s, "B", "host-b")
	freezeOwner(s)
	token := s.Token("held")
	enqueue(s, fakemodel.Text(answerFor(token)))
	post(s, chat, "While A hangs "+token)
	testThaw(s)
	awaitMessage(s, chat, answerFor(token))
	awaitMessage(s, control.ID, token)
	s.Check("the resumed owner keeps the lease", s.SUT.Running() && b.Running() && !servesTeams(b), "A serving, B standing by", b.Output())
	assertPeerQuiet(s, b, 0)
	s.Check("no takeover notice", countIn(s, control.ID, takeoverNoticeText) == 0, "0", lastSUT(s, control.ID))
	assertSingleFinal(s, chat, token)
}

func TestBatchHostDefersToInteractive(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "TAKEOVER-BATCH", harness.Options{
		Guarantees: []string{"F-XM-1"}, Budget: leaseScenarioLimit, Seam: sharedLeaseSeam("host-a"),
		Title: "shared home: when the owner hangs, an interactive standby takes over before a batch-job standby that noticed first",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "batch")
	b := s.NewPeer("batch", harness.PeerOptions{Seam: sharedLeaseSeam("host-b"), UserEnv: map[string]string{"SLURM_JOB_ID": "42"}})
	testOK(t, b.Start(s.Ctx()))
	waitLeaseReport(s, b)
	c := startStandby(s, "C", "host-c")
	s.CrashSUT()
	s.Require("interactive host C owns the lease", commandLimit, func() (bool, string) { return servesTeams(c), c.Output() })
	s.Check("batch host remains on standby", b.Running() && !servesTeams(b), "B running without ownership", b.Output())
	assertPeerQuiet(s, b, 0)
	token := s.Token("held")
	answerByPeer(s, c, chat, "After A hangs "+token, token)
	checkOwnerNotice(s, control.ID, "host-c")
}

func TestCrashMidTakeover(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "TAKEOVER-CRASH-MID", harness.Options{
		Guarantees: []string{"F-XM-1", "R-13"}, Budget: leaseScenarioLimit, Seam: sharedLeaseSeam("host-a"),
		Title: "shared home: a standby killed in the middle of a takeover leaves no state that blocks: a third host takes over from the last owner's store",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "crashmid")
	b := startStandby(s, "B", "host-b")
	s.CrashSUT()
	hold := s.Graph.AddFault(fakegraph.Fault{Name: "successor-start-held", Method: "GET", Kind: fakegraph.FaultLatency, Latency: commandLimit, Times: 1,
		Match: func(r fakegraph.Request) bool { return r.Instance == b.Instance() }})
	s.Require("B claims the lease while its first Graph read is held", commandLimit, func() (bool, string) {
		return hold.Fired() == 1, b.Output()
	})
	testOK(t, b.Crash(s.Ctx()))
	c := sharedPeer(s, "C", "host-c")
	testOK(t, c.Start(s.Ctx()))
	s.Require("host C owns the lease", commandLimit, func() (bool, string) { return servesTeams(c), c.Output() })
	token := s.Token("held")
	answerByPeer(s, c, chat, "After A hangs "+token, token)
	checkOwnerNotice(s, control.ID, "host-c")
}

// cxp sharedhome/standby_test.go and standby_locked_test.go
func TestStandbyTakeoverOnStaleOwner(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "STANDBY-TAKEOVER", harness.Options{
		Guarantees: []string{"F-XM-1", "R-13"}, Budget: leaseScenarioLimit, Seam: sharedLeaseSeam("host-a"),
		Title: "shared home: a foreground start on a second host is refused, a service-run standby waits with no Graph traffic, takes over within 2-3 min after the owner hangs and announces it once; the old owner is fenced and makes no Graph write",
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "standby")
	closeTakeoverSession(s)
	from := s.Graph.LastSeq()
	refused := s.RunCLIAs(commandLimit, harness.CLIAs{
		Hostname: "host-refused", Env: map[string]string{"XDG_RUNTIME_DIR": t.TempDir()}, Poll: true,
	}, "teams", "run")
	s.Check("foreground start with a live owner is refused", refused.Code > 0 && strings.Contains(refused.Combined, "host-a"),
		"exits naming the live owner", refused.Combined)
	reqs := s.Graph.Requests(fakegraph.RequestFilter{Since: from, Instance: "pih-cli"})
	s.Check("the refused start sends no Graph requests", len(reqs) == 0, "0", fmt.Sprint(reqs))
	b := startStandby(s, "B", "host-b")
	freezeOwner(s)
	checkStaleTakeover(s, b, control.ID, chat, "After A hangs")
	token := s.Token("after")
	answerByPeer(s, b, chat, "B keeps serving "+token, token)
	chats := 0
	for _, current := range s.Graph.Chats() {
		if strings.HasPrefix(current.Topic, "🏠") {
			chats++
		}
	}
	s.Check("both hosts share one control chat", chats == 1, "1", fmt.Sprint(chats))
}

func TestStandbyWaitsOutAFrozenWriter(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "STANDBY-LOCKED", harness.Options{
		Guarantees: []string{"F-XM-1", "R-13", "R-1"}, Budget: leaseScenarioLimit, Seam: sharedLeaseSeam("host-a"),
		Title: "shared home: an owner frozen inside a store write does not block the takeover: the standby copies the store without its lock, keeps every session, answers once, and the old owner makes no Graph write",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat := warmOwner(s, control, "locked")
	closeTakeoverSession(s)
	b := startStandby(s, "B", "host-b")
	path := entryStore(s)
	release, err := harness.HoldStoreWriteLock(path, commandLimit)
	testOK(t, err)
	defer release()
	freezeOwner(s)
	checkStaleTakeover(s, b, control.ID, chat, "While A is frozen")
}

func closeTakeoverSession(s *scenario) {
	s.T.Helper()
	// The SQLite owner and Pi's session writer have independent leases.
	// Leave the existing session closed so the successor can reopen it.
	terminal := attachTerminal(s, onePiSession(s))
	terminal.input(s, "/new\r")
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), "New session started")
	})
	testOK(s.T, terminal.link.Close())
}

func warmOwner(s *scenario, control fakegraph.ChatInfo, dir string) string {
	s.T.Helper()
	return warmOwnerWithPrompt(s, control, dir, "Owner A answers")
}

func warmOwnerWithPrompt(s *scenario, control fakegraph.ChatInfo, dir, prompt string) string {
	s.T.Helper()
	work, _ := newWorkChat(s, control, dir)
	token := s.Token("first")
	answerPrompt(s, work.ID, prompt+" "+token, token)
	awaitMessage(s, control.ID, token)
	waitOutboxSettled(s, entryStore(s))
	return work.ID
}

func startStandby(s *scenario, name, host string) harness.SUT {
	s.T.Helper()
	peer := sharedPeer(s, name, host)
	testOK(s.T, peer.Start(s.Ctx()))
	waitLeaseReport(s, peer)
	s.Check("standby waits while the owner is live", peer.Running() && !servesTeams(peer), "running on standby", peer.Output())
	assertPeerQuiet(s, peer, 0)
	return peer
}

func freezeOwner(s *scenario) {
	s.T.Helper()
	if !harness.Freeze(s.SUT) {
		s.T.Fatal("cannot freeze owner")
	}
	s.T.Cleanup(func() {
		if s.SUT.Running() {
			harness.Thaw(s.SUT)
		}
	})
}

func testThaw(s *scenario) {
	s.T.Helper()
	if !harness.Thaw(s.SUT) {
		s.T.Fatal("cannot thaw owner")
	}
}

func checkStaleTakeover(s *scenario, next harness.SUT, control, chat, prompt string) {
	s.T.Helper()
	token := s.Token("held")
	enqueue(s, fakemodel.Text(answerFor(token)))
	post(s, chat, prompt+" "+token)
	s.Require("standby obtains the stale lease", commandLimit, func() (bool, string) { return servesTeams(next), next.Output() })
	answer := answerFor(token)
	awaitMessage(s, chat, answer)
	finals := s.SUTMessagesContaining(chat, answer)
	s.Check("standby answers exactly once in the existing chat", len(finals) == 1 && finals[0].Instance == next.Instance(), next.Instance(), fmt.Sprint(finals))
	awaitMessage(s, control, token)
	checkOwnerNotice(s, control, "host-b")
	from, before := s.Graph.LastSeq(), s.SUT.Output()
	testThaw(s)
	s.Require("old owner stops serving Teams after the fence", commandLimit, func() (bool, string) {
		out := s.SUT.Output()
		return !s.SUT.Running() || strings.Contains(strings.TrimPrefix(out, before), "Teams lease: live"), out
	})
	s.Check("the fenced owner makes no Graph write", countGraphWrites(s, s.SUT.Instance(), from) == 0, "0", fmt.Sprint(s.RequestTail(8)))
}

func checkOwnerNotice(s *scenario, chat, host string) {
	s.T.Helper()
	_, seen := s.WaitSUTMessage(chat, takeoverNoticeText+" "+host, commandLimit)
	pollAfter(s, chat)
	s.Check("one takeover notice names "+host, seen && countIn(s, chat, takeoverNoticeText) == 1, "1", lastSUT(s, chat))
}

func countGraphWrites(s *scenario, instance string, from int64) int {
	n := 0
	for _, req := range s.Graph.Requests(fakegraph.RequestFilter{Since: from, Instance: instance}) {
		if req.Host == "graph.microsoft.com" && (req.Method == "POST" || req.Method == "PATCH" || req.Method == "PUT" || req.Method == "DELETE") {
			n++
		}
	}
	return n
}
