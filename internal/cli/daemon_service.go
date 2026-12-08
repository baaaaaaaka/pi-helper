package cli

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/baaaaaaaka/pi-helper/internal/service"
	"github.com/spf13/cobra"
)

func (o *rootOptions) daemonServiceSpec() (service.Spec, error) {
	exe, err := os.Executable()
	if err != nil {
		return service.Spec{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return service.Spec{}, err
	}
	host, err := daemonHostEntry()
	if err != nil {
		return service.Spec{}, err
	}
	config, err := o.path()
	if err != nil {
		return service.Spec{}, err
	}
	env := map[string]string{"PIH_HOST_ENTRY": host, "PIH_CONFIG": config}
	for _, key := range [...]string{"PI_CODING_AGENT_DIR", "PIH_STATE_DIR", "PIH_TEAMS_AUTH_CONFIG", "PIH_TEAMS_AUTH_PROFILE",
		"PIH_TEAMS_PROFILE", "PIH_TEAMS_MACHINE_LABEL", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		if value := os.Getenv(key); value != "" {
			env[key] = value
		}
	}
	return service.Spec{Executable: exe, WorkingDir: home, Environment: env}, nil
}

func (o *rootOptions) installDaemon(cmd *cobra.Command, _ []string) error {
	manager, err := o.serviceManager("")
	if err != nil {
		return err
	}
	spec, err := o.daemonServiceSpec()
	if err != nil {
		return err
	}
	yes, _ := cmd.Flags().GetBool("yes")
	noUAC, _ := cmd.Flags().GetBool("no-uac")
	if yes && noUAC {
		return errors.New("--yes and --no-uac cannot be combined")
	}
	prompt := service.Prompt{In: cmd.InOrStdin(), Out: cmd.ErrOrStderr()}
	switch {
	case yes:
		prompt.Policy = service.ApproveUAC
	case noUAC:
		prompt.Policy = service.SkipUAC
	}
	backend, err := manager.Install(cmd.Context(), spec, prompt)
	if err != nil {
		return err
	}
	return writeLine(cmd, "Teams service: %s", backend)
}

func teamsStop(cmd *cobra.Command, _ []string) error {
	_, cfg, err := teamsStatusPaths()
	if err != nil {
		return err
	}
	if cfg == nil {
		return errors.New("Teams is not configured")
	}
	host, _, err := daemonIdentity()
	if err != nil {
		return err
	}
	dir := filepath.Dir(cfg.Anchor)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if _, err := store.WriteStop(dir, store.StopRecord{Source: store.StopByCLI, Host: host, At: time.Now()}); err != nil {
		return err
	}
	return writeLine(cmd, "Teams is stopped.")
}

func teamsStart(cmd *cobra.Command, _ []string) error {
	_, cfg, err := teamsStatusPaths()
	if err != nil {
		return err
	}
	if cfg == nil {
		return errors.New("Teams is not configured")
	}
	if _, err := store.RemoveStop(filepath.Dir(cfg.Anchor)); err != nil {
		return err
	}
	return writeLine(cmd, "Teams is enabled.")
}
