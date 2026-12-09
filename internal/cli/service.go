package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/baaaaaaaka/pi-helper/internal/service"
	"github.com/spf13/cobra"
)

func (o *rootOptions) serviceManager(state string) (*service.Manager, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	if state == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return nil, err
		}
		state = filepath.Join(cache, "pih", "service")
	}
	return service.New(service.Config{
		GOOS: runtime.GOOS, Home: home, ConfigDir: base, StateDir: state, UID: fmt.Sprint(os.Getuid()),
		WSLDistro: os.Getenv("WSL_DISTRO_NAME"), WSLUser: os.Getenv("USER"), WindowsUser: os.Getenv("USERNAME"),
		ResolveRuntime: resolveServiceRuntime, WatchRuntime: watchServiceRuntime,
	})
}

func newTeamsServiceCmd(o *rootOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "service", Short: "Manage the Teams bridge background service"}
	cmd.AddCommand(
		o.installServiceCmd("install", "Install the Teams bridge user service"),
		o.installServiceCmd("bootstrap", "Install or repair the Teams bridge background service"),
		&cobra.Command{Use: "uninstall", Short: "Remove the Teams bridge user service", Args: cobra.NoArgs, RunE: o.uninstallService},
		&cobra.Command{Use: "doctor", Short: "Check local Teams service supervisor support", Args: cobra.NoArgs, RunE: o.serviceDoctor},
		o.supervisorCmd(), newTeamsServiceParkCmd(),
	)
	for _, action := range [...]service.Action{service.Enable, service.Disable, service.Start, service.Stop, service.Restart, service.Status} {
		cmd.AddCommand(o.serviceAction(action))
	}
	return cmd
}

func (o *rootOptions) installServiceCmd(name, short string) *cobra.Command {
	cmd := &cobra.Command{Use: name, Short: short, Args: cobra.NoArgs, RunE: o.installDaemon}
	cmd.Flags().Bool("yes", false, "Approve the Windows permission prompt")
	cmd.Flags().Bool("no-uac", false, "Skip the Windows permission prompt")
	return cmd
}

func (o *rootOptions) uninstallService(cmd *cobra.Command, _ []string) error {
	if err := rejectTeamsChildManagement("uninstall the Teams service", "helper restart now"); err != nil {
		return err
	}
	manager, err := o.serviceManager("")
	if err != nil {
		return err
	}
	return manager.Uninstall(cmd.Context())
}

func (o *rootOptions) serviceDoctor(cmd *cobra.Command, _ []string) error {
	manager, err := o.serviceManager("")
	if err != nil {
		return err
	}
	backend, err := manager.Backend(cmd.Context())
	if err != nil {
		return err
	}
	return writeLine(cmd, "Teams service: %s", backend)
}

func (o *rootOptions) serviceAction(action service.Action) *cobra.Command {
	var state string
	cmd := &cobra.Command{Use: string(action), Short: serviceActionHelp(action), Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if action == service.Start || action == service.Stop || action == service.Restart {
				if err := rejectTeamsChildManagement(string(action)+" the Teams service", "helper restart now"); err != nil {
					return err
				}
			}
			if action == service.Start || action == service.Restart {
				if err := errTeamsStoppedEverywhere(string(action) + "ed"); err != nil {
					return err
				}
			}
			manager, err := o.serviceManager(state)
			if err != nil {
				return err
			}
			use := action
			if use == service.Start && os.Getenv("PIH_TEAMS_STARTUP_KICK") == "1" {
				use = service.LoginStart
			}
			out, err := manager.Run(cmd.Context(), use)
			_, printErr := cmd.OutOrStdout().Write(out)
			return errors.Join(err, printErr)
		}}
	if action == service.Start {
		cmd.Flags().StringVar(&state, "state-dir", "", "Host-local service state directory")
		cmd.Flags().Lookup("state-dir").Hidden = true
	}
	return cmd
}

func serviceActionHelp(action service.Action) string {
	switch action {
	case service.Stop:
		return "Stop the Teams bridge service on this machine only"
	case service.Status:
		return "Show the Teams bridge service status"
	case service.Start:
		return "Start the Teams bridge service"
	case service.Restart:
		return "Restart the Teams bridge service"
	case service.Enable:
		return "Enable the Teams bridge user service"
	default:
		return "Disable the Teams bridge user service"
	}
}

func (o *rootOptions) supervisorCmd() *cobra.Command {
	var state string
	var fd int
	cmd := &cobra.Command{Use: "supervise", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) (err error) {
		if fd != 3 || state == "" {
			return errors.New("supervise requires --state-dir and --ready-fd=3")
		}
		manager, err := o.serviceManager(state)
		if err != nil {
			return err
		}
		ready := os.NewFile(uintptr(fd), "pih-service-ready")
		defer func() { err = errors.Join(err, ready.Close()) }()
		return manager.Supervise(cmd.Context(), ready)
	}}
	cmd.Flags().StringVar(&state, "state-dir", "", "Host-local service state directory")
	cmd.Flags().IntVar(&fd, "ready-fd", 0, "Inherited readiness pipe")
	return cmd
}
