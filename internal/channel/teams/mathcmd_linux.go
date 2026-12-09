package teams

import (
	"os/exec"
	"runtime"
	"syscall"
)

func runMathCommand(cmd *exec.Cmd) error {
	// Linux sends the parent-death signal when the thread that started the child exits.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return cmd.Run()
}
