package terminal

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
	"github.com/baaaaaaaka/pi-helper/internal/local/ansi"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"golang.org/x/sys/unix"
)

const doneFrame = "\x1b[?2026l"

func openPTY(t *testing.T, size attach.Size) (*os.File, *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	must(t, err)
	t.Cleanup(func() { closeStream(t, master) })
	fd := int(master.Fd())
	must(t, unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0))
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	must(t, err)
	must(t, unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(size.Rows), Col: uint16(size.Columns)}))
	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR|unix.O_NOCTTY, 0)
	must(t, err)
	t.Cleanup(func() { closeStream(t, slave) })
	return master, slave
}

func closeStream(t *testing.T, f *os.File) {
	t.Helper()
	if err := f.Close(); !errors.Is(err, os.ErrClosed) {
		must(t, err)
	}
}

func streamScreen(t *testing.T, stream *os.File, size attach.Size) (*monitor, func()) {
	t.Helper()
	m := newMonitor(t, size)
	done := make(chan error, 1)
	go func() { done <- readScreen(t.Context(), stream, m) }()
	finish := sync.OnceFunc(func() {
		closeStream(t, stream)
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
	t.Cleanup(finish)
	return m, finish
}

func readScreen(ctx context.Context, in io.Reader, out *monitor) error {
	const maxReads = 16384
	var buf [16 << 10]byte
	var tail []byte
	for i := 0; i < maxReads; i++ {
		n, err := in.Read(buf[:])
		if n > 0 {
			var writeErr error
			tail, writeErr = writeFrames(ctx, out, append(tail, buf[:n]...))
			if writeErr != nil {
				return writeErr
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, unix.EIO) || errors.Is(err, os.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return errors.New("terminal stream exceeded read limit")
}

func writeFrames(ctx context.Context, out *monitor, data []byte) ([]byte, error) {
	sent, offset := 0, 0
	for offset < len(data) {
		kind, n := ansi.Scan(data[offset:])
		if n == 0 {
			break
		}
		end := offset + n
		if kind == ansi.CSI && string(data[offset:end]) == doneFrame {
			if err := out.Write(ctx, data[sent:end]); err != nil {
				return nil, err
			}
			sent = end
		}
		offset = end
	}
	if sent < offset {
		if err := out.Write(ctx, data[sent:offset]); err != nil {
			return nil, err
		}
	}
	return append([]byte(nil), data[offset:]...), nil
}

func clientShell(f *fixture, ctx context.Context, script string) *exec.Cmd {
	cmd := f.command(ctx, "bash", "--noprofile", "--norc", "-ic", script, "terminal", f.binary, f.session)
	cmd.Env = append(cmd.Env, "PS1=", "PS2=", "PROMPT_COMMAND=")
	return cmd
}

const suspendScript = `
original=$(stty -g) || exit 1
"$1" open "$2"
[[ $(stty -g) == "$original" ]] || exit 2
printf '\nR8-STOPPED-CLEAN\n'
read -r
fg
[[ $(stty -g) == "$original" ]] || exit 3
printf '\nR8-EXIT-CLEAN\n'
`

func TestSuspendOnlyStopsClient(t *testing.T) {
	f := setup(t, profile{"xterm-256color", indexed})
	size := attach.Size{Columns: 80, Rows: 24}
	master, slave := openPTY(t, size)
	m, finish := streamScreen(t, master, size)
	cmd := clientShell(f, timeout(t), suspendScript)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	cold := time.Now()
	must(t, cmd.Start())
	closeStream(t, slave)
	exit := make(chan error, 1)
	go func() { exit <- cmd.Wait(); close(exit) }()
	t.Cleanup(func() {
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Error(err)
		}
		<-exit
	})
	assertInitialFrame(t, timedFirst(t, m, cold).screen)
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	must(t, f.model.Enqueue(fakemodel.Reply{Steps: []fakemodel.Step{
		fakemodel.Text("PTY run active"), gate, fakemodel.Text(" and finished while suspended"),
	}}))
	writeInput(t, master, "stay running after Ctrl+Z\r")
	if !gate.Wait(timeout(t)) {
		t.Fatal("model stream did not start")
	}
	m.await(t, fullscreen, "PTY run active", nil)
	writeInput(t, master, "\x1a")
	m.await(t, primary, "R8-STOPPED-CLEAN", nil)
	witness, start := f.connect(t, size)
	assertText(t, witness.firstFrame(t, start, busyBudget).screen.Lines, "PTY run active")
	gate.Release()
	complete := witness.await(t, "finished while suspended")
	witness.disconnect(t)
	writeInput(t, master, "\n")
	sameScreen(t, complete, next(t, timeout(t), m.first).screen)
	writeInput(t, master, "/quit\r")
	m.await(t, primary, "R8-EXIT-CLEAN", nil)
	must(t, next(t, timeout(t), exit))
	finish()
	m.fullscreen(t, 2)
}

func writeInput(t *testing.T, f *os.File, data string) {
	t.Helper()
	n, err := f.WriteString(data)
	must(t, err)
	if n != len(data) {
		t.Fatal(io.ErrShortWrite)
	}
}

const tmuxScript = `#!/bin/sh
set -eu
[ "$TERM" = tmux-256color ]
original=$(stty -g)
read -r _
"$R8_BINARY" open "$R8_SESSION"
[ "$(stty -g)" = "$original" ]
printf '\nR8-TMUX-CLEAN\n'
read -r _
"$R8_BINARY" open "$R8_SESSION"
[ "$(stty -g)" = "$original" ]
printf '\nR8-TMUX-REOPEN-CLEAN\n'
read -r _
`

func TestTmuxPane(t *testing.T) {
	f := setup(t, profile{"tmux-256color", indexed})
	socket := filepath.Join(f.root, "tmux")
	f.env = append(f.env, "R8_BINARY="+f.binary, "R8_SESSION="+f.session)
	script, config := filepath.Join(f.root, "pane"), filepath.Join(f.root, "tmux.conf")
	must(t, os.WriteFile(script, []byte(tmuxScript), 0700))
	must(t, os.WriteFile(config, []byte("set -g default-terminal tmux-256color\n"), 0600))
	tmuxRun(t, f, socket, "-f", config, "new-session", "-d", "-x", "80", "-y", "24", script)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), eventDeadline)
		defer cancel()
		out, err := f.command(ctx, "tmux", "-S", socket, "kill-server").CombinedOutput()
		if err != nil {
			t.Errorf("tmux cleanup: %v: %s", err, out)
		}
	})
	pipe := filepath.Join(f.root, "pane-stream")
	must(t, unix.Mkfifo(pipe, 0600))
	reader, err := os.OpenFile(pipe, os.O_RDWR|unix.O_NONBLOCK, 0600)
	must(t, err)
	m, finish := streamScreen(t, reader, attach.Size{Columns: 80, Rows: 24})
	tmuxRun(t, f, socket, "pipe-pane", "-t", "0", "cat > "+pipe)
	cold := time.Now()
	tmuxRun(t, f, socket, "send-keys", "-t", "0", "Enter")
	first := timedFirst(t, m, cold).screen
	assertInitialFrame(t, first)
	assertPane(t, f, socket, first)
	tmuxRun(t, f, socket, "send-keys", "-t", "0", "/quit", "Enter")
	m.await(t, primary, "R8-TMUX-CLEAN", nil)
	tmuxRun(t, f, socket, "send-keys", "-t", "0", "Enter")
	sameScreen(t, first, next(t, timeout(t), m.first).screen)
	assertPane(t, f, socket, first)
	tmuxRun(t, f, socket, "send-keys", "-t", "0", "/quit", "Enter")
	m.await(t, primary, "R8-TMUX-REOPEN-CLEAN", nil)
	finish()
	m.fullscreen(t, 2)
}

func timedFirst(t *testing.T, m *monitor, start time.Time) frame {
	t.Helper()
	got := next(t, timeout(t), m.first)
	checkLatency(t, start, got, idleBudget)
	return got
}

func assertPane(t *testing.T, f *fixture, socket string, want vtclient.Snapshot) {
	t.Helper()
	out := tmuxRun(t, f, socket, "capture-pane", "-p", "-t", "0")
	if got := strings.TrimSuffix(out, "\n"); got != strings.Join(want.Lines, "\n") {
		t.Fatalf("tmux pane differs from the terminal screen: %q", got)
	}
}

func tmuxRun(t *testing.T, f *fixture, socket string, args ...string) string {
	t.Helper()
	out, err := f.command(timeout(t), "tmux", append([]string{"-S", socket}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v: %v: %s", args, err, out)
	}
	return string(out)
}
