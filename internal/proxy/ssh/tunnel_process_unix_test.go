//go:build !windows

package ssh

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTunnelStopTerminatesProcessGroupDescendants(t *testing.T) {
	dir := t.TempDir()
	childPIDFile := filepath.Join(dir, "child.pid")
	writeTestExecutable(t, filepath.Join(dir, "ssh"), "#!/bin/sh\n"+
		"trap '' INT TERM\n"+
		"sleep 30 &\n"+
		"child=$!\n"+
		"echo $child > \"$TUNNEL_CHILD_PID_FILE\"\n"+
		"wait $child\n")
	t.Setenv("PATH", dir)
	t.Setenv("TUNNEL_CHILD_PID_FILE", childPIDFile)
	commands := hostKeyCommands{supportsAcceptNew: func() bool { return true }}

	tun, err := newTunnelWithHostKeys(TunnelConfig{Host: "example.com", Port: 22, User: "alice", SocksPort: 12345}, commands)
	if err != nil {
		t.Fatalf("NewTunnel: %v", err)
	}
	if err := tun.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	childPID := waitForTestPID(t, childPIDFile)
	if err := tun.Stop(50 * time.Millisecond); err == nil {
		t.Fatal("Stop unexpectedly reported a clean exit after forced process-group termination")
	}
	waitForTestProcessTermination(t, tun.PID(), childPID)
	if processGroupExists(tun.PID()) {
		t.Fatalf("tunnel process group %d still exists after Stop", tun.PID())
	}
	if err := syscall.Kill(childPID, 0); err == nil || !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("descendant process %d survived Stop: %v", childPID, err)
	}
}

const childPollInterval = 10 * time.Millisecond

func waitForTestPID(t *testing.T, path string) int {
	t.Helper()
	ctx := sshTestContext(t)
	tick := time.NewTicker(childPollInterval)
	defer tick.Stop()
	for {
		if data, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				return pid
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for child PID file %s: %v", path, ctx.Err())
		case <-tick.C:
		}
	}
}

func waitForTestProcessTermination(t *testing.T, pgid, pid int) {
	t.Helper()
	ctx := sshTestContext(t)
	tick := time.NewTicker(childPollInterval)
	defer tick.Stop()
	for processGroupExists(pgid) || testProcessExists(pid) {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for process group %d and child %d to exit: %v", pgid, pid, ctx.Err())
		case <-tick.C:
		}
	}
}

func sshTestContext(t *testing.T) context.Context {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		ctx, cancel := context.WithDeadline(t.Context(), deadline)
		t.Cleanup(cancel)
		return ctx
	}
	return t.Context()
}

func testProcessExists(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || !errors.Is(err, syscall.ESRCH)
}

func processGroupExists(pgid int) bool {
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
