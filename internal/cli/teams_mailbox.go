package cli

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/spf13/cobra"
)

const (
	teamsCLIRequestWait = 3 * time.Minute
	teamsCLIResultPoll  = 200 * time.Millisecond
)

func configuredTeams() (*app.TeamsConfig, error) {
	_, cfg, err := teamsStatusPaths()
	if err == nil && cfg == nil {
		err = errors.New("Teams is not configured")
	}
	return cfg, err
}

func newTeamsCLIRequestID(now time.Time) string {
	return fmt.Sprintf("%d-%s", now.UnixMilli(), strings.ToLower(rand.Text()))
}

func submitTeamsCLIRequest(cmd *cobra.Command, req engine.CLIRequest) (err error) {
	cfg, err := configuredTeams()
	if err != nil {
		return err
	}
	info, err := lease.Read(cfg.Anchor)
	if err != nil {
		return err
	}
	if !info.Exists {
		return errors.New("the Teams helper has not run on this machine yet; start it first (`pih teams run`)")
	}
	mail, err := exchange.Open(cfg.Anchor)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, mail.Close()) }()
	now := time.Now()
	req.ID = newTeamsCLIRequestID(now)
	if err := mail.Submit(exchange.CLIRequest(req)); err != nil {
		return err
	}
	if !info.Live(now, lease.ProductionStale) || info.Disabled {
		return writeLine(cmd, "The Teams helper is not running. The request is kept and runs when the helper starts (`pih teams start`, or `pih teams run`).")
	}
	if err := writeLine(cmd, "Waiting for the running Teams helper..."); err != nil {
		return err
	}
	return waitTeamsCLIResult(cmd, mail, req.ID)
}

func waitTeamsCLIResult(cmd *cobra.Command, mail *exchange.Store, id string) error {
	timer := time.NewTimer(teamsCLIRequestWait)
	defer timer.Stop()
	tick := time.NewTicker(teamsCLIResultPoll)
	defer tick.Stop()
	for {
		result, ok, err := mail.Result(id)
		if err != nil {
			return fmt.Errorf("read the helper's result: %w", err)
		}
		if ok {
			return printTeamsCLIResult(cmd, mail, id, result)
		}
		select {
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case <-timer.C:
			return writeLine(cmd, "The running Teams helper has not finished the request yet; it continues in the background.")
		case <-tick.C:
		}
	}
}

func printTeamsCLIResult(cmd *cobra.Command, mail *exchange.Store, id string, result exchange.CLIResult) error {
	if err := mail.Ack(id); err != nil {
		return err
	}
	if result.Error != "" {
		return errors.New(result.Error)
	}
	for _, line := range result.Lines {
		if err := writeLine(cmd, "%s", line); err != nil {
			return err
		}
	}
	return nil
}
