package cli

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/baaaaaaaka/pi-helper/internal/app"
)

func newTeamsPathCmd(root *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "path",
		Short: "Inspect or configure the PATH exposed to Teams-launched Pi",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(
		newTeamsPathStatusCmd(root),
		newTeamsPathModeCmd(root),
		newTeamsPathExplicitCmd(root),
		newTeamsPathShellCmd(root),
	)
	return cmd
}

func newTeamsPathStatusCmd(root *rootOptions) *cobra.Command {
	var showPath bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Resolve and report the effective Teams Pi PATH",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			config, err := root.path()
			if err != nil {
				return err
			}
			policy, err := app.LoadTeamsPath(cmd.Context(), app.TeamsPathConfig(config))
			if err != nil {
				return err
			}
			path, source, err := policy.Resolve(cmd.Context(), "", os.Getenv("PATH"))
			if err != nil {
				return err
			}
			hash := sha256.Sum256([]byte(path))
			if err := writeLine(cmd, "Mode: %s\nSource: %s\nPATH entries: %d\nPATH fingerprint: %x", policy.Mode, source, len(filepath.SplitList(path)), hash[:8]); err != nil {
				return err
			}
			if showPath {
				return writeLine(cmd, "PATH: %s", path)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&showPath, "show-path", false, "Print the complete resolved PATH")
	return cmd
}

func newTeamsPathModeCmd(root *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "mode <account-default|explicit>",
		Short: "Choose how Teams resolves the Pi PATH",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := strings.ToLower(strings.TrimSpace(args[0]))
			switch app.TeamsPathMode(mode) {
			case app.AccountDefault, app.ExplicitPath:
			default:
				return fmt.Errorf("unknown Teams Pi PATH mode %q", args[0])
			}
			return changeTeamsPath(root, cmd, func(policy *app.TeamsPathPolicy) {
				policy.Mode = app.TeamsPathMode(mode)
			}, "Teams Pi PATH mode: "+mode)
		},
	}
}

func newTeamsPathExplicitCmd(root *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "explicit <PATH>",
		Short: "Save an explicit PATH and select explicit mode",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] == "" {
				return fmt.Errorf("PATH must not be empty")
			}
			return changeTeamsPath(root, cmd, func(policy *app.TeamsPathPolicy) {
				policy.Mode, policy.Path = app.ExplicitPath, args[0]
			}, "Saved explicit Teams Pi PATH")
		},
	}
}

func newTeamsPathShellCmd(root *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "shell <absolute-shell-path|default>",
		Short: "Override or restore the account shell used by account-default mode",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			shell := strings.TrimSpace(args[0])
			clearOverride := strings.EqualFold(shell, "default") || strings.EqualFold(shell, "auto")
			if !clearOverride && (shell == "" || !filepath.IsAbs(shell)) {
				return fmt.Errorf("shell override must be an absolute path")
			}
			if clearOverride {
				shell = ""
			}
			message := "Teams Pi account shell: " + shell
			if clearOverride {
				message = "Teams Pi account shell: account database default"
			}
			return changeTeamsPath(root, cmd, func(policy *app.TeamsPathPolicy) {
				policy.Mode, policy.Shell = app.AccountDefault, shell
			}, message)
		},
	}
}

func changeTeamsPath(root *rootOptions, cmd *cobra.Command, change func(*app.TeamsPathPolicy), message string) error {
	config, err := root.path()
	if err != nil {
		return err
	}
	if err := app.UpdateTeamsPath(cmd.Context(), app.TeamsPathConfig(config), change); err != nil {
		return err
	}
	return writeLine(cmd, "%s", message)
}
