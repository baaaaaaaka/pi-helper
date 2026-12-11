//go:build unix

package cli

import (
	"context"
	"os"
	"syscall"
)

func selfRestart(ctx context.Context, entry string, args []string) int {
	if !waitRestartPause(ctx, selfRestartDelay) {
		return 0
	}
	argv := append([]string{os.Args[0]}, args...)
	if err := syscall.Exec(entry, argv, os.Environ()); err != nil {
		return reportRestartFailure(err)
	}
	return 0
}
