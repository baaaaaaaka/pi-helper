//go:build !windows

package harness

import (
	"errors"
	"os/exec"
	"syscall"
)

// setProcessGroup starts cmd in its own process group.
func setProcessGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func killPID(pid int) { _ = syscall.Kill(pid, syscall.SIGKILL) }

func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Freeze stops a SUT's helper process with SIGSTOP (a hung or partitioned
// host: no heartbeat, no request); Thaw resumes it.
func Freeze(sut SUT) bool { return signalPID(sut, syscall.SIGSTOP) }

// Thaw resumes a frozen SUT (SIGCONT).
func Thaw(sut SUT) bool { return signalPID(sut, syscall.SIGCONT) }

func signalPID(sut SUT, sig syscall.Signal) bool {
	p, ok := sut.(interface{ Pid() int })
	if !ok || p.Pid() == 0 {
		return false
	}
	return syscall.Kill(p.Pid(), sig) == nil
}
