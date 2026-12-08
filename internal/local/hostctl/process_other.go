//go:build !unix

package hostctl

import (
	"errors"
	"os"
	"os/exec"
)

func isolateProcess(*exec.Cmd) {}

func killProcess(cmd *exec.Cmd) error {
	err := cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}
