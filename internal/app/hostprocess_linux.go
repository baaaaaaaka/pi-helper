package app

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
)

func isolateHost(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

func hostRSS(pid int) int64 {
	f, err := os.Open(fmt.Sprintf("/proc/%d/statm", pid))
	if err != nil {
		return 0
	}
	defer f.Close()
	var total, resident int64
	if _, err := fmt.Fscan(io.LimitReader(f, 128), &total, &resident); err != nil {
		return 0
	}
	return resident * int64(os.Getpagesize())
}
