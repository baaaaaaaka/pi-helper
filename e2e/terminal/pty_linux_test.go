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

func streamScreen(t *testing.T, stream *os.File, replies io.Writer, size attach.Size) (*monitor, func()) {
	t.Helper()
	m := newMonitor(t, size)
	ctx, cancel := context.WithCancel(t.Context())
	screenDone, repliesDone := make(chan error, 1), make(chan error, 1)
	go func() { screenDone <- readScreen(ctx, stream, m) }()
	go func() { repliesDone <- writeReplies(ctx, m, replies) }()
	finish := sync.OnceFunc(func() {
		cancel()
		closeStream(t, stream)
		for _, err := range [...]error{<-screenDone, <-repliesDone} {
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, os.ErrClosed) {
				t.Error(err)
			}
		}
	})
	t.Cleanup(finish)
	return m, finish
}

func writeReplies(ctx context.Context, m *monitor, out io.Writer) error {
	const maxReplies = 256
	var reply [512]byte
	for range maxReplies {
		n, err := m.Read(ctx, reply[:])
		if err != nil {
			return err
		}
		if written, err := out.Write(reply[:n]); err != nil {
			return err
		} else if written != n {
			return io.ErrShortWrite
		}
	}
	return errors.New("terminal stream exceeded reply limit")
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
fg || exit $?
[[ $(stty -g) == "$original" ]] || exit 3
printf '\nR8-EXIT-CLEAN\n'
`

func TestSuspendOnlyStopsClient(t *testing.T) {
	f := setup(t, profile{"xterm-256color", indexed})
	size := attach.Size{Columns: 80, Rows: 24}
	master, slave := openPTY(t, size)
	m, finish := streamScreen(t, master, master, size)
	t.Cleanup(func() {
		if t.Failed() {
			finish()
			const diagnosticBytes = 4096
			t.Logf("PTY output tail: %q", m.output[max(0, len(m.output)-diagnosticBytes):])
		}
	})
	cmd := clientShell(f, t.Context(), suspendScript)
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
	assertInitialFrame(t, m.firstFrame(t, cold, idleBudget, nil).screen)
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
	sameScreen(t, complete, m.firstFrame(t, time.Time{}, 0, nil).screen)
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
	// tmux answers the queries itself. pipe-pane observes the same output.
	m, finish := streamScreen(t, reader, io.Discard, attach.Size{Columns: 80, Rows: 24})
	tmuxRun(t, f, socket, "pipe-pane", "-t", "0", "cat > "+pipe)
	cold := time.Now()
	tmuxRun(t, f, socket, "send-keys", "-t", "0", "Enter")
	first := m.firstFrame(t, cold, idleBudget, nil).screen
	assertInitialFrame(t, first)
	assertPane(t, f, socket, first)
	tmuxRun(t, f, socket, "send-keys", "-t", "0", "/quit", "Enter")
	m.await(t, primary, "R8-TMUX-CLEAN", nil)
	tmuxRun(t, f, socket, "send-keys", "-t", "0", "Enter")
	sameScreen(t, first, m.firstFrame(t, time.Time{}, 0, nil).screen)
	assertPane(t, f, socket, first)
	tmuxRun(t, f, socket, "send-keys", "-t", "0", "/quit", "Enter")
	m.await(t, primary, "R8-TMUX-REOPEN-CLEAN", nil)
	finish()
	m.fullscreen(t, 2)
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
