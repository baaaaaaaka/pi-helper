package scenarios

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

type scenarioTerminal struct {
	link   attach.Link
	screen *vtclient.Terminal
	result chan error
}

func connectTerminal(s *scenario, runtime, session string) (*scenarioTerminal, error) {
	size := attach.Size{Columns: 110, Rows: 35}
	screen, err := vtclient.New(size)
	if err != nil {
		return nil, err
	}
	link, err := app.OpenTerminal(s.T.Context(), filepath.Join(runtime, "pih"), session, size)
	if err != nil {
		return nil, err
	}
	x := &scenarioTerminal{link: link, screen: screen, result: make(chan error, 1)}
	go func() {
		_, err := link.Relay(s.T.Context(), screen, screen.Resizes())
		x.result <- err
	}()
	s.T.Cleanup(func() { _ = link.Close() })
	return x, nil
}

func attachTerminal(s *scenario, session string) *scenarioTerminal {
	s.T.Helper()
	x, err := connectTerminal(s, s.Env.Vars["XDG_RUNTIME_DIR"], session)
	testOK(s.T, err)
	x.awaitFrame(s, func(frame vtclient.Snapshot) bool { return frame.Modes.AlternateScreen && frame.Frames > 0 })
	return x
}

func (x *scenarioTerminal) awaitFrame(s *scenario, ready func(vtclient.Snapshot) bool) {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(s.T.Context(), commandLimit)
	defer cancel()
	const maxFrames = 4096
	for i := 0; i < maxFrames; i++ {
		if ready(x.screen.Snapshot()) {
			return
		}
		select {
		case <-x.screen.Updates():
		case err := <-x.result:
			s.T.Fatalf("Pi terminal ended before the expected frame: %v", err)
		case <-ctx.Done():
			s.T.Fatalf("Pi terminal did not reach the expected frame: %q", x.screen.Snapshot().Lines)
		}
	}
	s.T.Fatal("Pi terminal exceeded frame limit")
}

func (x *scenarioTerminal) input(s *scenario, text string) {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(s.T.Context(), commandLimit)
	defer cancel()
	testOK(s.T, x.screen.Send(ctx, []byte(text)))
}

func onePiSession(s *scenario) string {
	s.T.Helper()
	var path string
	s.Require("the active Pi session has a native file for attaching", commandLimit, func() (bool, string) {
		files, err := filepath.Glob(filepath.Join(s.Env.PiHome, "sessions", "*", "*.jsonl"))
		if err != nil || len(files) != 1 {
			return false, fmt.Sprintf("%d session files (%v)", len(files), err)
		}
		path = files[0]
		return true, path
	})
	return path
}

// cxp turns/shared_input_test.go
func TestSharedTeamsAndTUIInput(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "SHARED-INPUT", harness.Options{
		Guarantees: []string{"UX:F1"},
		Title:      "Teams defaults to steer, explicit queue stays separate, and native clients share both execution directions",
		Budget:     120 * time.Second,
	})
	modelCount(s, 5)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "shared-input")
	first, queued, extra, local := s.Token("first"), s.Token("queued"), s.Token("extra"), s.Token("local")
	start := fakemodel.NewBarrier()
	defer start.Release()
	final := fakemodel.NewBarrier()
	defer final.Release()
	enqueue(s, start, sharedToolCall())
	enqueue(s, final, fakemodel.Text(answerFor(first)))
	post(s, work.ID, "Initial task "+first)
	awaitBarrier(s, start)
	checkModelPrompt(s, 1, first)
	path := onePiSession(s)
	terminal := attachTerminal(s, path)
	post(s, work.ID, "helper queue Later task "+queued)
	awaitQueuedPrompt(s, work.ID, "Later task "+queued)
	enqueue(s, fakemodel.Text(answerFor(queued)))
	post(s, work.ID, "Change direction "+extra)
	awaitQueuedPrompt(s, work.ID, "Change direction "+extra)
	terminal.input(s, "TUI addition "+local+"\r")
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), "Steering: TUI addition "+local)
	})
	s.Check("neither steering input opens a concurrent model call", len(s.Model.RequestTimes()) == 1, "one call", fmt.Sprint(s.Model.RequestTimes()))
	start.Release()
	checkSharedBoundary(s, 2, local, extra)
	awaitMessage(s, work.ID, local)
	final.Release()
	awaitMessage(s, work.ID, answerFor(first))
	assertSingleFinal(s, work.ID, first)
	checkModelPrompt(s, 3, queued)
	awaitMessage(s, work.ID, answerFor(queued))
	checkNativeSteering(s, work.ID, terminal)
	s.Require("one owner notification for each of the three final answers", commandLimit, func() (bool, string) {
		count := len(s.SUTMessagesContaining(control.ID, "✅ Pi finished"))
		return count == 3, fmt.Sprint(count)
	})
}

func checkNativeSteering(s *scenario, chat string, terminal *scenarioTerminal) {
	external, extra := s.Token("external"), s.Token("foreignextra")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, sharedToolCall())
	enqueue(s, fakemodel.Text(answerFor(external)))
	terminal.input(s, "Native task "+external+"\r")
	awaitBarrier(s, gate)
	checkModelPrompt(s, 4, external)
	awaitMessage(s, chat, external)
	post(s, chat, "Teams addition "+extra)
	awaitQueuedPrompt(s, chat, "Teams addition "+extra)
	s.Check("Teams uses the running local terminal session", len(s.Model.RequestTimes()) == 4, "no concurrent call", fmt.Sprint(s.Model.RequestTimes()))
	gate.Release()
	checkSharedBoundary(s, 5, external, extra)
	awaitMessage(s, chat, answerFor(external))
	assertSingleFinal(s, chat, external)
}

// Pi admits steering between model calls in a single run. The stopped stream
// ends with a tool call so the next call can prove that steering was delivered.
func sharedToolCall() fakemodel.ToolCall {
	return fakemodel.ToolCall{Name: "bash", Arguments: `{"command":"true"}`}
}

func checkSharedBoundary(s *scenario, seq int, tokens ...string) {
	s.T.Helper()
	req := modelRequest(s, seq)
	for _, token := range tokens {
		s.Check("the next model call includes "+token, strings.Contains(req.Body, token), token, clipTail(req.Body, 500))
	}
}

// cxp turns/shared_input_test.go
func TestSharedTUIBeforeTeamsWorkChat(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "SHARED-LOCAL-FIRST", harness.Options{
		Title:   "a local session attaches before its Teams Work chat exists, then Teams steers that same backend",
		NoStart: true,
		Budget:  90 * time.Second,
	})
	modelCount(s, 2)
	cwd := s.Env.WorkDir(t, "local-first")
	seed := seedLocalSession(s, 1, cwd, dashboardFixtureTime(), "old private prompt", "old private answer")
	s.StartSUT()
	control := readyControlChat(s)
	terminal := attachTerminal(s, seed.path)
	s.Check("opening the older Pi session creates no work chat yet", len(s.Graph.Chats()) == 1, "only control chat", fmt.Sprint(s.Graph.Chats()))
	active, extra := s.Token("active"), s.Token("extra")
	startLocalBeforeTeams(s, control.ID, terminal, "Local first "+active, active, "Teams addition "+extra, extra)
}

func startLocalBeforeTeams(s *scenario, control string, terminal *scenarioTerminal, first, token, steer, extra string) {
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, sharedToolCall())
	enqueue(s, fakemodel.Text(answerFor(token)))
	terminal.input(s, first+"\r")
	awaitBarrier(s, gate)
	checkModelPrompt(s, 1, token)
	var chat string
	s.Require("the first terminal prompt creates a Work chat", commandLimit, func() (bool, string) {
		for _, c := range s.Graph.Chats() {
			if c.ID != control && countIn(s, c.ID, token) > 0 {
				chat = c.ID
				return true, c.Topic
			}
		}
		return false, "terminal prompt absent from Teams"
	})
	post(s, chat, steer)
	awaitQueuedPrompt(s, chat, steer)
	s.Check("adoption keeps the first request and does not publish old history", len(s.Model.RequestTimes()) == 1 &&
		countIn(s, chat, "old private") == 0, "one call, 0 private messages", fmt.Sprint(s.Transcript(chat, 9)))
	gate.Release()
	checkSharedBoundary(s, 2, token, extra)
	awaitMessage(s, chat, answerFor(token))
	assertSingleFinal(s, chat, token)
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), answerFor(token))
	})
}

func TestQuitTerminalAndResumeFromTeams(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "TERMINAL-QUIT", harness.Options{
		Guarantees: []string{"UX:F4"},
		Title:      "Pi quits on /quit and the next Teams message resumes the session",
		Budget:     90 * time.Second,
		Golden:     harness.GoldenOptions{Skip: "Pi terminal-specific lifecycle"},
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "terminal-quit")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Before quit "+first, first)
	terminal := attachTerminal(s, onePiSession(s))
	quitScenarioTerminal(s, terminal)
	next := s.Token("next")
	answerPrompt(s, work.ID, "After quit "+next, next)
	req := modelRequest(s, 2)
	s.Check("Teams resumes the same Pi history", strings.Contains(req.Body, first), first, clip(req.Body, 500))
}

func quitScenarioTerminal(s *scenario, terminal *scenarioTerminal) {
	s.T.Helper()
	terminal.input(s, "/quit\r")
	ctx, cancel := context.WithTimeout(s.T.Context(), commandLimit)
	defer cancel()
	select {
	case err := <-terminal.result:
		if err != nil && !errors.Is(err, context.Canceled) {
			s.T.Fatalf("terminal /quit: %v", err)
		}
	case <-ctx.Done():
		s.T.Fatal("Pi terminal did not exit after /quit")
	}
}

// cxp turns/shared_input_test.go
func TestSharedNewTUIStartsBeforeTeamsChat(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "SHARED-NEW-TUI", harness.Options{
		Title:  "new cxp TUI session joins the helper backend before its first prompt",
		Budget: 90 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	dir := s.Env.WorkDir(t, "new-tui")
	first := seedLocalSession(s, 1, dir, dashboardFixtureTime())
	second := seedLocalSession(s, 2, dir, dashboardFixtureTime())
	left, right := attachTerminal(s, first.path), attachTerminal(s, second.path)
	s.Check("two empty terminals have distinct Pi sessions", first.id != second.id && len(s.Graph.Chats()) == 1,
		"distinct IDs and only the Control chat", fmt.Sprint(s.Graph.Chats()))
	testOK(t, right.link.Close())
	local, extra := s.Token("local"), s.Token("extra")
	startLocalBeforeTeams(s, control.ID, left, "New local task "+local, local, "New Teams addition "+extra, extra)
}

func TestControlAKeepsPiEditorBinding(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "TERMINAL-CTRL-A", harness.Options{
		Guarantees: []string{"UX:E6"},
		Title:      "Ctrl+A uses Pi's input editor",
		Budget:     60 * time.Second,
		Golden:     harness.GoldenOptions{Skip: "Pi terminal-specific key binding"},
	})
	readyControlChat(s)
	dir := s.Env.WorkDir(t, "key-binding")
	fixture := seedLocalSession(s, 1, dir, dashboardFixtureTime())
	terminal := attachTerminal(s, fixture.path)
	terminal.input(s, "end-marker")
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), "end-marker")
	})
	terminal.input(s, "\x01start-marker-")
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), "start-marker-end-marker")
	})
}

func TestRemoteTerminalIsReadOnly(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "REMOTE-TERMINAL", harness.Options{
		Guarantees: []string{"UX:F5"},
		Title:      "a second host follows shared Pi history and cannot attach to the owner's terminal",
		Budget:     90 * time.Second,
		Seam:       sharedLeaseSeam("host-a"),
		Golden:     harness.GoldenOptions{Skip: "pih's host-local terminal behavior"},
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "remote-terminal")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Open terminal here "+first, first)
	path := onePiSession(s)
	owner := attachTerminal(s, path)
	owner.input(s, "owner-local-draft")
	testRemoteLease(s, path)
	owner.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), "owner-local-draft")
	})
}

func testRemoteLease(s *scenario, path string) {
	s.T.Helper()
	runtime := filepath.Join(s.Env.Vars["XDG_RUNTIME_DIR"], "remote")
	b := s.NewPeer("B", harness.PeerOptions{
		Seam:    sharedLeaseSeam("host-b"),
		UserEnv: map[string]string{"XDG_RUNTIME_DIR": runtime},
	})
	testOK(s.T, b.Start(s.Ctx()))
	waitLeaseReport(s, b)
	_, err := connectTerminal(s, runtime, path)
	if err == nil {
		s.T.Error("a remote terminal took the owner host's write lease")
		return
	}
	text := strings.ToLower(err.Error())
	s.Check("remote terminal names the owner and gives the SSH hint",
		strings.Contains(text, "host-a") && strings.Contains(text, "ssh"),
		"ssh host-a", text)
	assertPeerQuiet(s, b, 0)
}
