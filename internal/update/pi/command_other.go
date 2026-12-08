//go:build !linux

package pi

import "os/exec"

func guardCommand(*exec.Cmd) {}
