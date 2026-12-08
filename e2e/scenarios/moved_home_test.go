package scenarios

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp sharedhome/moved_home_test.go
func TestMovedHomeResumesOnTheNewMachine(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "MOVED-HOME", harness.Options{
		Guarantees: []string{"F-XM-1", "R-1", "R-10"}, Budget: leaseScenarioLimit, Seam: sharedLeaseSeam("host-a"),
		Title: "a clean home move preserves the Teams chat and its Pi history and processes the gap once",
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "moved")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Before the move "+first, first)
	awaitMessage(s, control.ID, first)
	waitMirrorReady(s)
	p1, a1 := "Question before move", "Answer before move"
	local := seedLivePiSession(s, 1, "move-local", "", p1, a1)
	mirror := waitMirrorAnswer(s, a1)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	moved := copyScenarioHome(s)
	p2, a2 := "Question during move", "Answer during move"
	newPath := filepath.Join(moved.PiHome, "sessions", filepath.Base(filepath.Dir(local.path)), filepath.Base(local.path))
	appendPiTurn(s, newPath, 2, p2, a2)
	token := s.Token("gap")
	enqueue(s, fakemodel.Text(answerFor(token)))
	post(s, work.ID, "During the move "+token)
	from := s.Graph.LastSeq()
	b := startMovedOwner(s, moved)
	awaitMessage(s, work.ID, answerFor(token))
	assertPeerFinal(s, b, work.ID, token)
	awaitMessage(s, mirror.ID, a2)
	onceEach(s, mirror.ID, "Pi move", p1, a1, p2, a2)
	assertSingleFinal(s, work.ID, first)
	checkOwnerNotice(s, control.ID, "host-b")
	notice := lastSUT(s, control.ID)
	s.Check("the takeover names both machines", strings.Contains(notice, "host-a") && strings.Contains(notice, "host-b"), "host-a and host-b", notice)
	s.Check("moving a session does not republish recovery history", countIn(s, mirror.ID, "Recovered history") == 0, "0", lastSUT(s, mirror.ID))
	writes := countGraphWrites(s, b.Instance(), from)
	s.Check("the moved helper sends only bounded writes", writes <= 30, "at most 30", fmt.Sprint(writes))
}

// cxp sharedhome/moved_live_test.go
func TestCopiedHomeOldMachineStoppedFirst(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "MOVED-LIVE-STOPPED", harness.Options{
		Guarantees: []string{"F-XM-1", "R-1"}, Budget: 150 * time.Second, Seam: sharedLeaseSeam("host-a"),
		Title: "the new owner skips work already answered after the copy and the old owner stands down on restart",
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "moved")
	quiet, _ := newWorkChat(s, control, "quiet")
	moved, before, taken := copyWhileOwnerRuns(s, control.ID, work.ID)
	s.StopSUT()
	after := s.Token("after")
	enqueue(s, fakemodel.Text(answerFor(after)))
	post(s, work.ID, "After the old machine stopped "+after)
	b := startMovedOwner(s, moved)
	awaitMessage(s, work.ID, answerFor(after))
	assertPeerFinal(s, b, work.ID, after)
	checkCopiedWork(s, work.ID, taken, before, after)
	s.Check("no skip notice in untouched chats", countIn(s, quiet.ID, skipMovedText)+countIn(s, control.ID, skipMovedText) == 0, "0", s.OutputTail(400))
	from := s.Graph.LastSeq()
	s.StartSUT()
	checkMovedStandDown(s, from)
}

func TestCopiedHomeBothMachinesRun(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "MOVED-LIVE-BOTH", harness.Options{
		Guarantees: []string{"F-XM-1", "R-1"}, Budget: 150 * time.Second, Seam: sharedLeaseSeam("host-a"),
		Title: "the original copy stops serving after the successor's takeover notice",
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "moved")
	moved, before, taken := copyWhileOwnerRuns(s, control.ID, work.ID)
	b := startMovedOwner(s, moved)
	checkOwnerNotice(s, control.ID, "host-b")
	reqs := s.Graph.Requests(fakegraph.RequestFilter{Method: "POST", ChatID: control.ID, Instance: b.Instance()})
	var from int64
	for _, req := range reqs {
		if strings.Contains(req.Body, takeoverNoticeText+" host-b") {
			from = req.Seq
			break
		}
	}
	s.Check("the new copy posted the takeover notice", from > 0, "one notice from B", fmt.Sprint(reqs))
	checkMovedStandDown(s, from)
	next := s.Token("next")
	answerByPeer(s, b, work.ID, "After the stand-down "+next, next)
	checkCopiedWork(s, work.ID, taken, before, next)
}

const skipMovedText = "Not run here: the helper on host-a already took these requests"

func copyWhileOwnerRuns(s *scenario, control, chat string) (*harness.Env, string, string) {
	s.T.Helper()
	before, taken := s.Token("before"), s.Token("taken")
	answerPrompt(s, chat, "Before the copy "+before, before)
	awaitMessage(s, control, before)
	path := entryStore(s)
	waitOutboxSettled(s, path)
	testOK(s.T, harness.FreezeOutsideStoreWrite(s.SUT, path))
	moved := func() *harness.Env {
		defer testThaw(s)
		return copyScenarioHome(s)
	}()
	answerPrompt(s, chat, "After the copy "+taken, taken)
	awaitMessage(s, control, taken)
	waitOutboxSettled(s, path)
	return moved, before, taken
}

func copyScenarioHome(s *scenario) *harness.Env {
	s.T.Helper()
	home := filepath.Join(s.Env.Root, "machine-b", "home")
	testOK(s.T, os.MkdirAll(home, 0o700))
	cmd := exec.CommandContext(s.Ctx(), "cp", "-a", s.Env.Home+"/.", home)
	if out, err := cmd.CombinedOutput(); err != nil {
		s.T.Fatalf("copy isolated home: %v: %s", err, out)
	}
	return s.Env.MovedTo(s.T, home)
}

func startMovedOwner(s *scenario, env *harness.Env) harness.SUT {
	s.T.Helper()
	b := s.NewPeer("B", harness.PeerOptions{Env: env, Seam: sharedLeaseSeam("host-b")})
	testOK(s.T, b.Start(s.Ctx()))
	s.Require("the moved store becomes owned by B", commandLimit, func() (bool, string) { return servesTeams(b), b.Output() })
	return b
}

func checkMovedStandDown(s *scenario, from int64) {
	s.T.Helper()
	reason := "a copy of this state took over and the helper now runs on host-b"
	s.Require("the original copy stands down", commandLimit, func() (bool, string) {
		out := s.SUT.Output()
		return strings.Contains(out, reason) || !s.SUT.Running(), clipTail(out, 500)
	})
	s.Check("the old copy reports why it stood down", strings.Contains(s.SUT.Output(), reason), reason, clipTail(s.SUT.Output(), 500))
	s.Check("the original copy writes nothing after the takeover", countGraphWrites(s, s.SUT.Instance(), from) == 0, "0", fmt.Sprint(s.RequestTail(10)))
	out, code := s.RunCLI(commandLimit, "teams", "status")
	s.Check("status explains the stand-down and how to start again", code == 0 && strings.Contains(out, reason) && strings.Contains(out, "pih teams start"), reason, out)
}

func checkCopiedWork(s *scenario, chat, taken, before, after string) {
	s.T.Helper()
	awaitMessage(s, chat, skipMovedText)
	notices := s.SUTMessagesContaining(chat, skipMovedText)
	s.Check("one notice lists only the task taken after the copy", len(notices) == 1 && strings.Contains(notices[0].PlainText(), taken) &&
		!strings.Contains(notices[0].PlainText(), before) && !strings.Contains(notices[0].PlainText(), after), taken, fmt.Sprint(notices))
	for _, token := range [...]string{before, taken, after} {
		assertSingleFinal(s, chat, token)
		s.Check("once-only model request "+token, countPrompts(s, token) == 1, "1", fmt.Sprint(countPrompts(s, token)))
	}
}

func assertPeerFinal(s *scenario, peer harness.SUT, chat, token string) {
	s.T.Helper()
	finals := s.SUTMessagesContaining(chat, answerFor(token))
	s.Check("the moved owner answers exactly once", len(finals) == 1 && finals[0].Instance == peer.Instance(), peer.Instance(), fmt.Sprint(finals))
}
