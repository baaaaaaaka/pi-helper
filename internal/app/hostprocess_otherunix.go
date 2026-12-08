//go:build unix && !linux

package app

import (
	"os/exec"
	"syscall"
)

func isolateHost(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func hostRSS(int) int64 { return 0 }
