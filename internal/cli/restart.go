package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

const (
	serviceManagedEnv     = "PIH_SERVICE_MANAGED"
	daemonRestartExitCode = 75
	selfRestartDelay      = time.Second
	maxSelfRestarts       = 999
)

// RunMain runs the installed runtime handoff or executes the CLI in-process.
// When an unsupervised daemon asks to restart (exit 75, e.g. `helper restart now`
// or an applied update), it replaces the process with the binary on disk so
// manual/nohup/foreground runs keep serving instead of stopping.
func RunMain(ctx context.Context, args []string) int {
	// Capture the path before an installer can replace the file and make Linux
	// report "/path/to/pih (deleted)".
	entry := cleanExecutable()
	code := runOnce(ctx, args)
	if !shouldSelfRestart(ctx, code, os.LookupEnv) || entry == "" {
		return code
	}
	return selfRestart(ctx, entry, args)
}

func runOnce(ctx context.Context, args []string) int {
	if handled, code := StartInstalled(ctx, args); handled {
		return code
	}
	return Execute(ctx, args, os.Stdin, os.Stdout, os.Stderr)
}

func cleanExecutable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(exe, " (deleted)")
}

func shouldSelfRestart(ctx context.Context, code int, lookup func(string) (string, bool)) bool {
	if code != daemonRestartExitCode || ctx.Err() != nil {
		return false
	}
	if v, _ := lookup(serviceManagedEnv); v == "1" {
		return false
	}
	// A runtime child returns 75 to its stable launcher; the top-level process restarts.
	if v, _ := lookup("PIH_STABLE_ENTRY"); v != "" {
		return false
	}
	// The E2E harness observes exit 75 itself to track process generations.
	if v, _ := lookup(testseam.Env); v != "" {
		return false
	}
	return true
}

func waitRestartPause(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func reportRestartFailure(err error) int {
	_, _ = fmt.Fprintf(os.Stderr, "Error: pih self-restart failed: %v\n", err)
	return daemonRestartExitCode
}
