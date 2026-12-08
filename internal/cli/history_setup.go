package cli

import (
	"errors"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/spf13/cobra"
)

func runDefaultTui(cmd *cobra.Command, o *rootOptions) error {
	args := cmd.Flags().Args()
	dash := cmd.ArgsLenAtDash()
	if dash >= 0 && dash < len(args) {
		return errors.New("unexpected args after -- (use `pih run` to run commands)")
	}
	profile, _, err := runArgs(args, dash)
	if err != nil {
		return err
	}
	return o.runHistoryTUI(cmd, profile, defaultHistoryRefresh)
}

func (o *rootOptions) setupBeforeHistory(cmd *cobra.Command, cfg config.Config, agent, profile string) (config.Config, error) {
	if cfg.ProxyEnabled != nil || len(cfg.Profiles) > 0 {
		// Pi checks model availability when the session opens. Setup only needs
		// to start the SDK before the first frame when defaults are missing.
		model, _, err := (setup.PiDefaults{AgentDir: agent}).ReadDefaults()
		if err != nil || model != "" {
			return cfg, err
		}
	}
	if err := o.firstRun(cmd, profile); err != nil {
		return cfg, err
	}
	return o.readConfig()
}
