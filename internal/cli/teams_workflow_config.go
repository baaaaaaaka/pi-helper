package cli

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/channel"
	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/spf13/cobra"
)

const teamsWorkflowApplyWait = 15 * time.Second

type workflowChange string

const (
	workflowSaved   workflowChange = ""
	workflowApplied workflowChange = "The running Teams helper applied the change."
	workflowPending workflowChange = "The running Teams helper has not picked the change up yet; it applies it within a few seconds or at its next start."
)

func submitTeamsWorkflow(cmd *cobra.Command, req exchange.WorkflowRequest) (change workflowChange, err error) {
	cfg, err := configuredTeams()
	if err != nil {
		return workflowSaved, err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Anchor), 0700); err != nil {
		return workflowSaved, err
	}
	info, err := lease.Read(cfg.Anchor)
	if err != nil {
		return workflowSaved, err
	}
	mail, err := exchange.Open(cfg.Anchor)
	if err != nil {
		return workflowSaved, err
	}
	defer func() { err = errors.Join(err, mail.Close()) }()
	now := time.Now()
	rev := newTeamsCLIRequestID(now)
	if err := mail.SetWorkflow(rev, req); err != nil {
		return workflowSaved, err
	}
	if info.Disabled || !info.Live(now, lease.ProductionStale) {
		return workflowSaved, nil
	}
	timer := time.NewTimer(teamsWorkflowApplyWait)
	defer timer.Stop()
	applied, err := waitTeamsWorkflow(cmd.Context(), mail, rev, timer.C)
	if err != nil {
		return workflowPending, err
	}
	if applied {
		return workflowApplied, nil
	}
	return workflowPending, nil
}

func changeTeamsWorkflow(cmd *cobra.Command, req exchange.WorkflowRequest) error {
	change, err := submitTeamsWorkflow(cmd, req)
	if err != nil {
		return err
	}
	if err := writeLine(cmd, "Teams workflow notifications %s.", workflowEnabledLabel(req.Enabled)); err != nil {
		return err
	}
	if req.Enabled {
		if err := writeLine(cmd, "Webhook URL file: configured (%s)", workflowSecretFileStatus(req.WebhookURLFile)); err != nil {
			return err
		}
	}
	if change != workflowSaved {
		return writeLine(cmd, "%s", change)
	}
	return nil
}

func readTeamsWorkflow(cfg *app.TeamsConfig) (current exchange.WorkflowRequest, pending *exchange.WorkflowRequest, err error) {
	info, err := lease.Read(cfg.Anchor)
	if err != nil {
		return current, nil, err
	}
	mail, err := exchange.OpenReadOnly(cfg.Anchor)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return current, nil, err
	}
	if err == nil {
		defer func() { err = errors.Join(err, mail.Close()) }()
		req, _, ok, err := mail.Workflow()
		if err != nil {
			return current, nil, err
		}
		if ok {
			if info.Disabled || !info.Live(time.Now(), lease.ProductionStale) {
				return req, nil, nil
			}
			pending = &req
		}
	}
	st, err := openTeamsStatusStore(info)
	if err != nil {
		return current, pending, err
	}
	if st != nil {
		defer func() { err = errors.Join(err, st.Close()) }()
		current, err = app.ReadWorkflow(st)
		return current, pending, err
	}
	snap, err := app.ReadSnapshot(cfg.SnapshotPath())
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return snap.Workflow, pending, err
}

func printTeamsWorkflowStatus(cmd *cobra.Command) error {
	cfg, err := configuredTeams()
	if err != nil {
		return err
	}
	current, pending, err := readTeamsWorkflow(cfg)
	if err != nil {
		return err
	}
	if err := writeLine(cmd, "Teams workflow notifications: %s\nStore: %s", workflowEnabledLabel(current.Enabled), cfg.Anchor); err != nil {
		return err
	}
	if current.Enabled {
		if err := writeLine(cmd, "Webhook URL file: configured (%s)", workflowSecretFileStatus(current.WebhookURLFile)); err != nil {
			return err
		}
	}
	if pending != nil {
		return writeLine(cmd, "Pending change: %s (waiting for the running Teams helper)", workflowEnabledLabel(pending.Enabled))
	}
	return nil
}

func (o *rootOptions) testTeamsWorkflow(cmd *cobra.Command, file string) error {
	if file != "" {
		if _, err := submitTeamsWorkflow(cmd, exchange.WorkflowRequest{Enabled: true, WebhookURLFile: file}); err != nil {
			return err
		}
	} else {
		cfg, err := configuredTeams()
		if err != nil {
			return err
		}
		current, pending, err := readTeamsWorkflow(cfg)
		if err != nil {
			return err
		}
		if pending != nil {
			current = *pending
		}
		if !current.Enabled || current.WebhookURLFile == "" {
			return errors.New("Teams workflow notifications are disabled")
		}
		file = current.WebhookURLFile
	}
	url, err := chteams.ReadWebhookURLFile(file)
	if err != nil {
		return err
	}
	return o.withTeamsHTTP(cmd.Context(), func(client *http.Client) error {
		notice := channel.OwnerNotice{Heading: "✅ Pi helper notification test", Hint: "Workflow card delivery is configured."}
		if err := chteams.NewWorkflowNotifier(url, client).Notify(cmd.Context(), notice); err != nil {
			return err
		}
		return writeLine(cmd, "Teams workflow test card accepted.")
	})
}

func waitTeamsWorkflow(ctx context.Context, mail *exchange.Store, revision string, deadline <-chan time.Time) (bool, error) {
	tick := time.NewTicker(teamsCLIResultPoll)
	defer tick.Stop()
	for {
		_, current, pending, err := mail.Workflow()
		if err != nil || !pending {
			return !pending && err == nil, err
		}
		if current != revision {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-deadline:
			return false, nil
		case <-tick.C:
		}
	}
}
