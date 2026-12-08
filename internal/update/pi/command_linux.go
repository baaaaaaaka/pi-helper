package pi

import (
	"os/exec"
	"syscall"
)

func guardCommand(cmd *exec.Cmd) {
	// npm writes the version prefix directly. Stop it if the installer dies
	// and releases the update lock before the command has finished.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
