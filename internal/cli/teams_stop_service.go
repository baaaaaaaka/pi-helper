package cli

import (
	"errors"
	"fmt"

	"github.com/baaaaaaaka/pi-helper/internal/service"
	"github.com/spf13/cobra"
)

func (o *rootOptions) teamsStartService(cmd *cobra.Command) (bool, error) {
	manager, err := o.serviceManager("")
	if err != nil {
		return false, err
	}
	installed, running, err := manager.Installation(cmd.Context())
	if err != nil {
		return false, err
	}
	if !installed {
		return false, nil
	}
	if running {
		return true, writeLine(cmd, "The Teams service on this machine is running; it resumes within a minute.")
	}
	if _, err := manager.Run(cmd.Context(), service.Start); err != nil {
		return true, errors.Join(err, writeLine(cmd, "The Teams service on this machine is not running and could not be started (%v); start it with `pih teams service start`, or run `pih teams run`.", err))
	}
	return true, writeLine(cmd, "Started the Teams service on this machine.")
}

func errTeamsStoppedEverywhere(action string) error {
	_, cfg, err := teamsStatusPaths()
	if err != nil || cfg == nil {
		return err
	}
	desc, err := teamsStopDescription(cfg.Anchor)
	if err != nil || desc == "" {
		return err
	}
	return fmt.Errorf("%s\nThe Teams service was not %s: it would only stand by until then", desc, action)
}
