//go:build !windows

package ssh

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

type tunnelProcessHandle struct{}

func configureTunnelCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	attr := cmd.SysProcAttr
	if attr == nil {
		attr = &syscall.SysProcAttr{}
	}
	attr.Setpgid = true
	cmd.SysProcAttr = attr
}

func attachTunnelProcess(*exec.Cmd) tunnelProcessHandle { return tunnelProcessHandle{} }

func closeTunnelProcess(tunnelProcessHandle) {}

func terminateTunnelProcess(cmd *exec.Cmd, _ tunnelProcessHandle, done <-chan struct{}, grace time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	select {
	case <-done:
		return os.ErrProcessDone
	default:
	}
	pid := cmd.Process.Pid
	if err := syscall.Kill(-pid, syscall.SIGINT); err != nil {
		if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
			return err
		}
	}
	if grace > 0 {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-done:
			return nil
		case <-timer.C:
		}
	}
	select {
	case <-done:
		return nil
	default:
	}

	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
	return nil
}
