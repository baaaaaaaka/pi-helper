package cli

import (
	"fmt"
	"strconv"

	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/spf13/cobra"
)

// newProcessIdentityCmd prints the boot id and a process's start time the way
// the Go lease records them, one per line ("missing" for a gone process). Pi
// hosts on Windows call it instead of PowerShell, whose cold start can take
// seconds on a busy machine.
func newProcessIdentityCmd() *cobra.Command {
	return &cobra.Command{Use: "process-identity <pid>", Hidden: true, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pid, err := strconv.Atoi(args[0])
			if err != nil || pid <= 0 {
				return fmt.Errorf("invalid process id %q", args[0])
			}
			alive, start := lease.ProcessState(pid)
			switch {
			case !alive:
				start = "missing"
			case start == "":
				start = "unknown"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s\n%s\n", app.OSBootID(), start)
			return err
		}}
}
