//go:build unix

package sessionlease_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
)

const processRootEnv = "PIH_TEST_SESSIONLEASE_ROOT"

func TestTwoProcessesClaimSameKey(t *testing.T) {
	root := t.TempDir()
	a, b := startContender(t, root), startContender(t, root)
	a.advance(t)
	b.advance(t)
	x, y := a.read(t), b.read(t)
	switch {
	case x == "held" && y == "busy":
		a.advance(t)
	case y == "held" && x == "busy":
		b.advance(t)
	default:
		t.Fatalf("want one holder and one busy contender, got %q and %q", x, y)
	}
	a.wait(t)
	b.wait(t)
}

func TestKilledLocalHolderCanBeReplaced(t *testing.T) {
	root := t.TempDir()
	child := startContender(t, root)
	child.advance(t)
	if got := child.read(t); got != "held" {
		t.Fatalf("child: %q", got)
	}
	self := lease.Local("local", "local-boot")
	m := manager(t, root, self, fixedClock)
	busy(t, m, sessionID)
	child.kill(t)
	h := acquire(t, m, sessionID)
	if got := inspect(t, m, sessionID).Owner.PID; got != self.PID {
		t.Fatalf("successor PID = %d, want %d", got, self.PID)
	}
	mustRelease(t, h)
}

func TestSessionLeaseContender(t *testing.T) {
	root := os.Getenv(processRootEnv)
	if root == "" {
		return
	}
	// Direct output keeps the pipe protocol independent of testing's log output.
	m := manager(t, root, lease.Local("local", "local-boot"), fixedClock)
	fmt.Fprintln(os.Stdout, "ready")
	readGate(t)
	h, err := m.Acquire(sessionID)
	if errors.Is(err, sessionlease.ErrBusy) {
		fmt.Fprintln(os.Stdout, "busy")
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stdout, "held")
	readGate(t)
	mustRelease(t, h)
}

func readGate(t *testing.T) {
	t.Helper()
	var b [1]byte
	if _, err := io.ReadFull(os.Stdin, b[:]); err != nil {
		t.Fatal(err)
	}
}

type contender struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func startContender(t *testing.T, root string) *contender {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSessionLeaseContender$")
	cmd.Env = append(os.Environ(), processRootEnv+"="+root, "GORACE=atexit_sleep_ms=0")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	c := &contender{cmd, in, bufio.NewReader(out)}
	if got := c.read(t); got != "ready" {
		t.Fatalf("child readiness: %q", got)
	}
	return c
}

func (c *contender) advance(t *testing.T) {
	t.Helper()
	if _, err := c.in.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
}

func (c *contender) read(t *testing.T) string {
	t.Helper()
	var line [32]byte
	for i := range line {
		b, err := c.out.ReadByte()
		if err != nil {
			t.Fatal(err)
		}
		if b == '\n' {
			return string(line[:i])
		}
		line[i] = b
	}
	t.Fatalf("invalid child response: %q", line)
	return ""
}

func (c *contender) wait(t *testing.T) {
	t.Helper()
	if err := c.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func (c *contender) kill(t *testing.T) {
	t.Helper()
	if err := c.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := c.cmd.Wait(); !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("child did not exit with SIGKILL: %v", err)
	}
}
