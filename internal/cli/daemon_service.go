package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/service"
	"github.com/spf13/cobra"
)

func (o *rootOptions) daemonServiceSpec(goos string) (service.Spec, error) {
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
	env := map[string]string{"PIH_HOST_ENTRY": host, "PIH_CONFIG": config, serviceManagedEnv: "1"}
	for _, key := range [...]string{"PI_CODING_AGENT_DIR", "PIH_STATE_DIR", "PIH_TEAMS_AUTH_CONFIG", "PIH_TEAMS_AUTH_PROFILE",
		"PIH_TEAMS_PROFILE", "PIH_TEAMS_MACHINE_LABEL", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		if value := os.Getenv(key); value != "" {
			env[key] = value
		}
	}
	if goos == "darwin" {
		var inherited []string
		for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
			if filepath.IsAbs(dir) {
				inherited = append(inherited, dir)
			}
		}
		if len(inherited) > 0 {
			env["PATH"] = strings.Join(inherited, string(os.PathListSeparator))
		}
	}
	return service.Spec{Executable: exe, WorkingDir: home, Environment: env}, nil
}

func (o *rootOptions) installDaemon(cmd *cobra.Command, _ []string) error {
	manager, err := o.serviceManager("")
	if err != nil {
		return err
	}
	spec, err := o.daemonServiceSpec(runtime.GOOS)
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
	install := manager.Install
	if cmd.Name() == "bootstrap" {
		install = manager.Bootstrap
	}
	backend, err := install(cmd.Context(), spec, prompt)
	if err != nil {
		return err
	}
	return writeLine(cmd, "Teams service: %s", backend)
}
