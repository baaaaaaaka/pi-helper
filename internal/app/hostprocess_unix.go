//go:build unix

package app

import (
	"errors"
	"os/exec"
	"syscall"
)

func killHost(cmd *exec.Cmd) error {
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
