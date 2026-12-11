//go:build !unix

package cli

import (
	"context"
	"os"
	"os/exec"
)

func selfRestart(ctx context.Context, entry string, args []string) int {
	for restart := 0; restart < maxSelfRestarts; restart++ {
		if !waitRestartPause(ctx, selfRestartDelay) {
			return 0
		}
		child := exec.CommandContext(ctx, entry, args...)
		// Mark the child so only this top-level loop restarts on exit 75.
		child.Env = append(os.Environ(), "PIH_STABLE_ENTRY="+entry)
		child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
		code := exitCodeFor(child.Run())
		if code != daemonRestartExitCode || ctx.Err() != nil {
			return code
		}
	}
	return daemonRestartExitCode
}
