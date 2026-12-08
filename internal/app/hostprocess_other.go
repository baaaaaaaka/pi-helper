//go:build !unix

package app

import (
	"errors"
	"os"
	"os/exec"
)

func isolateHost(*exec.Cmd) {}

func hostRSS(int) int64 { return 0 }

func killHost(cmd *exec.Cmd) error {
	err := cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}
