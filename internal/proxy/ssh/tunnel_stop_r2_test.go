//go:build !windows

package ssh

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"testing"
	"time"
)

const (
	tunnelStopTestTimeout = 30 * time.Second
	interruptFixtureEnv   = "PIH_TEST_SSH_INTERRUPT_FIXTURE"
	interruptFixtureReady = "ready\n"
)

func TestTunnelStopAcceptsOpenSSHInterruptExit(t *testing.T) {
	t.Run("requested shutdown", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), tunnelStopTestTimeout)
		defer cancel()
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestOpenSSHInterruptFixture$")
		cmd.Env = append(cmd.Environ(), interruptFixtureEnv+"=1")
		ready, notify, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer ready.Close()
		cmd.Stdout = notify
		cmd.Stderr = os.Stderr
		tun := &Tunnel{cmd: cmd, done: make(chan struct{})}
		configureTunnelCommand(cmd)
		startErr := tun.Start()
		if err := errors.Join(startErr, notify.Close()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { <-tun.Done() })
		var message [len(interruptFixtureReady)]byte
		if _, err := io.ReadFull(ready, message[:]); err != nil || string(message[:]) != interruptFixtureReady {
			t.Fatalf("fake ssh readiness: %q, %v", message, err)
		}
		if err := tun.Stop(tunnelStopTestTimeout); err != nil {
			t.Fatalf("graceful OpenSSH shutdown: %v", err)
		}
		requireOpenSSHExit255(t, tun.Wait())
	})
	t.Run("early failure", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), tunnelStopTestTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "exit 255")
		configureTunnelCommand(cmd)
		tun := &Tunnel{cmd: cmd, done: make(chan struct{})}
		if err := tun.Start(); err != nil {
			t.Fatal(err)
		}
		<-tun.Done()
		requireOpenSSHExit255(t, tun.Stop(tunnelStopTestTimeout))
	})
}

func TestOpenSSHInterruptFixture(t *testing.T) {
	if os.Getenv(interruptFixtureEnv) != "1" {
		return
	}
	// A shell can inherit an ignored SIGINT disposition even with a trap.
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	if _, err := io.WriteString(os.Stdout, interruptFixtureReady); err != nil {
		t.Fatal(err)
	}
	<-interrupt
	os.Exit(255)
}

func requireOpenSSHExit255(t *testing.T, err error) {
	t.Helper()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 255 {
		t.Fatalf("OpenSSH exit = %v, want exit status 255", err)
	}
}
