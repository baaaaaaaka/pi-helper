//go:build !windows

package ssh

import (
	"bufio"
	"errors"
	"os/exec"
	"testing"
	"time"
)

func TestTunnelStopAcceptsOpenSSHInterruptExit(t *testing.T) {
	start := func(script string) *Tunnel {
		t.Helper()
		cmd := exec.Command("/bin/sh", "-c", script)
		configureTunnelCommand(cmd)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stdin.Close() })
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		tun := &Tunnel{cmd: cmd, done: make(chan struct{})}
		if err := tun.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tun.Stop(0) })
		if script != "exit 255" {
			if ready, err := bufio.NewReader(stdout).ReadString('\n'); ready != "ready\n" || err != nil {
				t.Fatalf("fake ssh readiness: %q, %v", ready, err)
			}
		}
		return tun
	}
	t.Run("requested shutdown", func(t *testing.T) {
		tun := start("trap 'exit 255' INT; printf 'ready\\n'; read -r line")
		if err := tun.Stop(5 * time.Second); err != nil {
			t.Fatalf("graceful OpenSSH shutdown: %v", err)
		}
	})
	t.Run("early failure", func(t *testing.T) {
		tun := start("exit 255")
		<-tun.Done()
		var exit *exec.ExitError
		if err := tun.Stop(5 * time.Second); !errors.As(err, &exit) || exit.ExitCode() != 255 {
			t.Fatalf("OpenSSH quit on its own: %v", err)
		}
	})
}
