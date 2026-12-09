//go:build !linux

package teams

import "os/exec"

func runMathCommand(cmd *exec.Cmd) error { return cmd.Run() }
