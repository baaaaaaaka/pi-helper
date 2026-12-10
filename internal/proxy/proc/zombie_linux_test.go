package proc

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"
)

func TestIsAliveTreatsLinuxZombieAsDead(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	defer func() {
		if err := cmd.Wait(); err != nil {
			t.Errorf("reap child: %v", err)
		}
	}()
	pid := cmd.Process.Pid
	// WNOWAIT observes the exit while leaving the child visible in procfs.
	var status unix.Siginfo
	if err := unix.Waitid(unix.P_PID, pid, &status, unix.WEXITED|unix.WNOWAIT, nil); err != nil {
		t.Fatalf("observe child exit: %v", err)
	}
	if !isLinuxZombie(pid) || IsAlive(pid) {
		t.Fatalf("expected exited but unreaped pid %d to be a zombie", pid)
	}
}
