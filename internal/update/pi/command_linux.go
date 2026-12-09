package pi

import (
	"os/exec"
	"syscall"
)

func guardCommand(cmd *exec.Cmd) {
	// Stop npm after the installer dies so the abandoned stage stops growing.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
