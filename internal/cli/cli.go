package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
)

type rootOptions struct {
	configPath, upgradePiPath string
	upgradePi                 bool
}

func Execute(ctx context.Context, args []string, in io.Reader, out, stderr io.Writer) int {
	cmd := newRootCmd()
	cmd.SetArgs(append([]string{}, args...))
	cmd.SetIn(in)
	cmd.SetOut(out)
	cmd.SetErr(stderr)
	return exitCodeFor(cmd.ExecuteContext(ctx))
}

func exitCodeFor(err error) int {
	if err == nil {
		return 0
	}
	var daemon daemonRestartError
	if errors.As(err, &daemon) {
		return daemon.ExitCode()
	}
	var child *exec.ExitError
	if errors.As(err, &child) && child.ExitCode() > 0 {
		return child.ExitCode()
	}
	return 1
}

func newRootCmd() *cobra.Command {
	opts := &rootOptions{}
	cmd := &cobra.Command{
		Use:          "pih [profile]",
		Short:        "Browse Pi history in a terminal UI",
		SilenceUsage: true,
		Version:      buildVersion(),
		Args:         cobra.MaximumNArgs(1),
		RunE:         opts.root,
	}
	cmd.PersistentFlags().StringVar(&opts.configPath, "config", "", "Override config file path (default: OS user config dir)")
	cmd.Flags().BoolVar(&opts.upgradePi, "upgrade-pi", false, "Install or upgrade the pih-managed Pi CLI")
	cmd.Flags().StringVar(&opts.upgradePiPath, "upgrade-pi-path", "", "Upgrade an explicit external Pi executable instead (requires --upgrade-pi)")
	cmd.CompletionOptions.DisableDefaultCmd = true
	cmd.AddCommand(
		newInitCmd(opts), newSetupCmd(opts), newDoctorCmd(opts), newRunCmd(opts),
		newProxyCmd(opts), newProviderCmd(opts), newSecretCmd(opts), newTeamsCmd(opts),
		newUpgradeCmd(opts), newSelftestCmd(opts), newHistoryCmd(), newSkillsCmd(),
		newDaemonCmd(opts), newOpenCmd(),
		pending("tui", "Browse Pi history in a terminal UI", "history TUI (M17)"),
		pending("delegate", "Manage cross-machine delegation", "delegation (M22)"),
	)
	rejectUnknownSubcommands(cmd)
	return cmd
}

func (o *rootOptions) root(cmd *cobra.Command, args []string) error {
	if strings.TrimSpace(o.upgradePiPath) != "" && !o.upgradePi {
		return errors.New("--upgrade-pi-path requires --upgrade-pi")
	}
	if o.upgradePi {
		return o.runPiUpgrade(cmd, args)
	}
	profile := ""
	if len(args) == 1 {
		profile = args[0]
		cfg, err := o.readConfig()
		if err != nil {
			return err
		}
		if _, found := cfg.FindProfile(profile); !found {
			return fmt.Errorf("unknown command %q for %q", profile, cmd.Name())
		}
	}
	if err := o.firstRun(cmd, profile); err != nil {
		return err
	}
	return unavailable("history TUI (M17)")
}

// Cobra otherwise permits unknown actions in command groups with a help handler.
func rejectUnknownSubcommands(cmd *cobra.Command) {
	if cmd.HasSubCommands() && cmd.Run == nil && cmd.RunE == nil {
		cmd.Args = cobra.NoArgs
		cmd.RunE = func(c *cobra.Command, _ []string) error { return c.Help() }
	}
	for _, sub := range cmd.Commands() {
		rejectUnknownSubcommands(sub)
	}
}

func pending(use, description, component string) *cobra.Command {
	return &cobra.Command{
		Use: use, Short: description,
		RunE: func(*cobra.Command, []string) error { return unavailable(component) },
	}
}

func unavailable(component string) error {
	return fmt.Errorf("%s is unavailable in this build", component)
}
