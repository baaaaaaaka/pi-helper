package scenarios

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
)

func TestThirdPartyDialogStaysInTerminal(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "TERMINAL-EXTENSION-QUESTIONS", harness.Options{
		Guarantees: []string{"UX:F6"},
		Title:      "a third-party Pi dialog can be answered from the terminal",
		Budget:     90 * time.Second,
		Golden:     harness.GoldenOptions{Skip: "Pi extension-specific dialog"},
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	dir := s.Env.WorkDir(t, "third-party-dialog")
	ext := filepath.Join(dir, ".pi", "extensions")
	testOK(t, os.MkdirAll(ext, 0o700))
	const plugin = `export default function (pi) {
    pi.registerCommand("fixture-dialog", { handler: async (_args, ctx) => {
        const result = await ctx.ui.input("Third-party input", "");
        ctx.ui.notify("Local answer: " + result, "info");
    }});
}
`
	testOK(t, os.WriteFile(filepath.Join(ext, "dialog.ts"), []byte(plugin), 0o600))
	work, _ := newWorkChat(s, control, "third-party-dialog")
	token := s.Token("before")
	answerPrompt(s, work.ID, "Prepare session "+token, token)
	awaitMessage(s, control.ID, token)
	terminal := attachTerminal(s, onePiSession(s))
	terminal.input(s, "/fixture-dialog\r")
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), "Third-party input")
	})
	_, _ = s.WaitSUTMessage(work.ID, "waiting for TUI input", commandLimit)
	terminal.input(s, "terminal-only-answer\r")
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), "Local answer: terminal-only-answer")
	})
	s.Check("Teams received one generic notice and no dialog content", countIn(s, work.ID, "waiting for TUI input") == 1 &&
		countIn(s, work.ID, "Third-party input") == 0 && countIn(s, work.ID, "terminal-only-answer") == 0,
		"one generic notice", fmt.Sprint(s.Transcript(work.ID, 12)))
}

func TestPiWithoutBridgeQueuesTeamsInput(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "TERMINAL-NO-BRIDGE", harness.Options{
		Guarantees: []string{"UX:F7"},
		Title:      "Teams follows Pi without extensions and queues work until Pi leaves",
		Budget:     120 * time.Second,
		Golden:     harness.GoldenOptions{Skip: "Pi no-extensions behavior"},
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, dir := newWorkChat(s, control, "no-bridge")
	warm := s.Token("warm")
	answerPrompt(s, work.ID, "Create linked session "+warm, warm)
	awaitMessage(s, control.ID, warm)
	local, queued := s.Token("direct"), s.Token("queued")
	path := onePiSession(s)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate, fakemodel.Text(answerFor(local)))
	child := startUnbridgedPi(s, dir, path, local)
	awaitUnbridgedRequest(s, child, gate)
	checkModelPrompt(s, 2, local)
	s.StartSUT()
	pollAfter(s, work.ID)
	post(s, work.ID, "Run after Pi exits "+queued)
	_, _ = s.WaitSUTMessage(work.ID, "read-only", commandLimit)
	s.Check("a held request does not call Pi while the native session owns the file", countPrompts(s, queued) == 0,
		"0 held calls", fmt.Sprint(countPrompts(s, queued)))
	enqueue(s, fakemodel.Text(answerFor(queued)))
	gate.Release()
	<-child.done
	if child.err != nil {
		t.Fatalf("Pi without extensions: %v: %s", child.err, clip(child.output.String(), 1000))
	}
	checkModelPrompt(s, 3, queued)
	awaitMessage(s, work.ID, answerFor(queued))
	awaitMessage(s, work.ID, answerFor(local))
	s.Check("one read-only notice while queued", countIn(s, work.ID, "read-only") == 1, "1", fmt.Sprint(countIn(s, work.ID, "read-only")))
}

type unbridgedPi struct {
	done   chan struct{}
	err    error
	output bytes.Buffer
}

func startUnbridgedPi(s *scenario, dir, path, token string) *unbridgedPi {
	s.T.Helper()
	entry, err := filepath.Abs("../../node/pi-launcher/src/main.ts")
	testOK(s.T, err)
	ctx, cancel := context.WithTimeout(s.T.Context(), 2*commandLimit)
	child := exec.CommandContext(ctx, "node", entry, "--no-extensions", "--session", path, "-p", "Local task "+token)
	child.Dir = dir
	child.Env = append(child.Environ(), "HOME="+s.Env.Home, "XDG_STATE_HOME="+s.Env.StateDir,
		"PI_CODING_AGENT_DIR="+s.Env.PiHome, "PIH_HOST_ID=e2ehost", "PI_OFFLINE=1", "PIH_PI_ENTRY="+s.Opts.UserEnv["PIH_PI_ENTRY"],
		"PIH_OPEN_BIN="+requiredFile(s.T, binaryEnv))
	run := &unbridgedPi{done: make(chan struct{})}
	child.Stdout, child.Stderr = &run.output, &run.output
	if err := child.Start(); err != nil {
		cancel()
		s.T.Fatal(err)
	}
	go func() {
		run.err = child.Wait()
		close(run.done)
	}()
	s.T.Cleanup(func() {
		cancel()
		<-run.done
	})
	return run
}

func awaitUnbridgedRequest(s *scenario, child *unbridgedPi, gate *fakemodel.Barrier) {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(s.T.Context(), commandLimit)
	defer cancel()
	reached := make(chan bool, 1)
	go func() { reached <- gate.Wait(ctx) }()
	select {
	case <-child.done:
		s.T.Fatalf("Pi without extensions exited before its model request: %v: %s",
			child.err, clip(child.output.String(), 1000))
	case ok := <-reached:
		if !ok {
			s.T.Fatal("Pi without extensions did not call the model")
		}
	}
}
