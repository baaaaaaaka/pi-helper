//go:build pih_host_integration && linux

package vtclient_test

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

// The import returns after the production entry point starts listening.
const bootstrap = `
import { pathToFileURL } from "node:url";
const [main, ...args] = process.argv.slice(1);
process.argv = [process.execPath, main, ...args];
await import(pathToFileURL(main));
console.log("M11_HOST_READY");
`

const widget = `
export default function (pi) {
  pi.on("session_start", (_event, ctx) => {
    ctx.ui.setWidget("m11", () => ({
      render(width) { return ["M11-WIDTH-" + width]; },
      invalidate() {},
    }));
  });
}
`

func TestHostAttachResizeReplaceSuspendAndReconnect(t *testing.T) {
	f := startHost(t)
	first := f.attach(t, 80)
	waitScreen(t, first, "M11-WIDTH-80")
	t.Logf("cold load and first frame: %v", time.Since(f.started))
	if err := first.console.Resize(attach.Size{Columns: 100, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, first, "M11-WIDTH-100")
	first.send(t, "m11-draft")
	waitScreen(t, first, "m11-draft")

	start := time.Now()
	second := f.attach(t, 80)
	waitScreen(t, second, "m11-draft")
	t.Logf("warm attach and first frame: %v", time.Since(start))
	first.closed(t, attach.Replaced)

	second.send(t, "\x1a")
	second.closed(t, attach.Suspended)
	third := f.attach(t, 80)
	waitScreen(t, third, "m11-draft")
	// /quit is interpreted by Pi after the draft is cleared.
	third.send(t, "\x03/quit\r")
	third.closed(t, attach.Detached)
}

func TestHostShellSurvivesDisconnect(t *testing.T) {
	f := startHost(t)
	f.write(t, "probe.sh", "printf 'run\\n' >> executions\nprintf 'M11-SHELL-WAITING\\n'\nread answer < gate\nprintf 'M11-SHELL-RESULT:%s\\n' \"$answer\"\n")
	gate := filepath.Join(f.cwd, "gate")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Fatal(err)
	}
	first := f.attach(t, 80)
	waitScreen(t, first, "M11-WIDTH-80")
	first.send(t, "!sh probe.sh\r")
	waitScreen(t, first, "M11-SHELL-WAITING")
	if err := first.session.Close(); err != nil {
		t.Fatal(err)
	}
	first.closed(t, "")

	writer, err := os.OpenFile(gate, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = writer.WriteString("released\n")
	if err := errors.Join(err, writer.Close()); err != nil {
		t.Fatal(err)
	}
	second := f.attach(t, 80)
	waitScreen(t, second, "M11-SHELL-RESULT:released")
	runs, err := os.ReadFile(filepath.Join(f.cwd, "executions"))
	if err != nil || string(runs) != "run\n" {
		t.Fatalf("shell executions: %q (%v)", runs, err)
	}
}

type hostFixture struct {
	cwd      string
	endpoint attach.Endpoint
	started  time.Time
}

func startHost(t *testing.T) hostFixture {
	t.Helper()
	root := t.TempDir()
	f := hostFixture{cwd: root, endpoint: attach.Endpoint{Path: filepath.Join(root, "run", "s"), Token: "m11-fixture"}}
	agent := filepath.Join(root, "agent")
	dirs := []string{filepath.Dir(f.endpoint.Path), filepath.Join(root, ".pi", "extensions"), filepath.Join(agent, "sessions")}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.write(t, ".pi/extensions/m11.ts", widget)
	f.write(t, "agent/settings.json", `{"tuiMode":"fullscreen","enableInstallTelemetry":false}`)
	main, err := filepath.Abs("../../node/pih-host/src/main.ts")
	if err != nil {
		t.Fatal(err)
	}
	piEntry := os.Getenv("PIH_PI_ENTRY")
	if piEntry == "" {
		t.Fatal("PIH_PI_ENTRY must point to the offline Pi fixture")
	}

	cmd := exec.CommandContext(t.Context(), "node", "--input-type=module", "-e", bootstrap, main,
		f.endpoint.Path, root, filepath.Join(agent, "sessions"))
	cmd.Env = append(os.Environ(), "PI_OFFLINE=1", "PIH_HOST_TOKEN="+f.endpoint.Token,
		"PI_CODING_AGENT_DIR="+agent, "NODE_DISABLE_COLORS=1")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	f.started = time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { finishHost(t, cmd) })
	awaitReady(t, stdout)
	return f
}

func awaitReady(t *testing.T, stdout io.Reader) {
	t.Helper()
	scanner := bufio.NewScanner(stdout)
	const maxStartupLines = 64
	for i := 0; i < maxStartupLines && scanner.Scan(); i++ {
		if scanner.Text() == "M11_HOST_READY" {
			return
		}
		t.Log(scanner.Text())
	}
	t.Fatalf("pih-host did not listen: %v", scanner.Err())
}

func finishHost(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Error(err)
	}
	if err := cmd.Wait(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || !exit.Sys().(syscall.WaitStatus).Signaled() {
			t.Error(err)
		}
	}
	if usage, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
		t.Logf("pih-host peak RSS: %d KiB", usage.Maxrss)
	}
}

func (f hostFixture) write(t *testing.T, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.cwd, name), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

type connected struct {
	console *vtclient.Terminal
	session *attach.Session
	done    chan closeResult
}

type closeResult struct {
	reason attach.Reason
	err    error
}

func (f hostFixture) attach(t *testing.T, columns int) connected {
	t.Helper()
	size := attach.Size{Columns: columns, Rows: 24}
	console, err := vtclient.New(size)
	if err != nil {
		t.Fatal(err)
	}
	if err := console.Write(t.Context(), []byte("original shell")); err != nil {
		t.Fatal(err)
	}
	session, err := attach.Open(t.Context(), f.endpoint, size)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	done := make(chan closeResult, 1)
	go func() {
		reason, err := session.Relay(t.Context(), console, console.Resizes())
		done <- closeResult{reason, err}
	}()
	return connected{console, session, done}
}

func (c connected) send(t *testing.T, data string) {
	t.Helper()
	if err := c.console.Send(t.Context(), []byte(data)); err != nil {
		t.Fatal(err)
	}
}

func (c connected) closed(t *testing.T, expected attach.Reason) {
	t.Helper()
	result := <-c.done
	if result.reason != expected || (expected != "" && result.err != nil) {
		t.Fatalf("terminal closed with %q, %v, want %q", result.reason, result.err, expected)
	}
	final := c.console.Snapshot()
	if final.Modes != vtclient.DefaultModes() || final.Lines[0] != "original shell" {
		t.Fatalf("terminal did not restore: %+v", final)
	}
}

func waitScreen(t *testing.T, c connected, part string) {
	t.Helper()
	ctx := t.Context()
	for {
		frame := c.console.Snapshot()
		if frame.Modes.AlternateScreen && frame.Frames > 0 && strings.Contains(strings.Join(frame.Lines, "\n"), part) {
			return
		}
		select {
		case <-c.console.Updates():
		case result := <-c.done:
			t.Fatalf("waiting for %q: %q, %v", part, result.reason, result.err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
