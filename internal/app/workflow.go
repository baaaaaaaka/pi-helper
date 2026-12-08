package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	workflowEnabled = "workflow_enabled"
	workflowURLFile = "workflow_webhook_url_file"
)

func readWorkflow(st *store.Store) (setting exchange.WorkflowRequest, err error) {
	err = st.Read(func(tx *store.Tx) error {
		on, _, err := tx.Meta(workflowEnabled)
		if err != nil {
			return err
		}
		setting.Enabled = strings.EqualFold(strings.TrimSpace(on), "true")
		if setting.Enabled {
			setting.WebhookURLFile, _, err = tx.Meta(workflowURLFile)
		}
		return err
	})
	return setting, err
}

func applyWorkflowRequest(st *store.Store, mail *exchange.Store) error {
	req, rev, ok, err := mail.Workflow()
	if err != nil || !ok {
		return err
	}
	if req.Enabled {
		if _, err := chteams.ReadWebhookURLFile(req.WebhookURLFile); err != nil {
			return errors.Join(fmt.Errorf("Workflow request dropped: %w", err), mail.ClearWorkflow(rev))
		}
	}
	if err := st.Update(func(tx *store.Tx) error {
		if req.Enabled {
			if err := tx.SetMeta(workflowURLFile, req.WebhookURLFile); err != nil {
				return err
			}
		}
		return tx.SetMeta(workflowEnabled, fmt.Sprint(req.Enabled))
	}); err != nil {
		return err
	}
	// A newer request may have arrived while the business store was updated.
	return mail.ClearWorkflow(rev)
}

type teamsWorkflowNotifier struct {
	st     *store.Store
	client *http.Client
	log    *diagnostics
}

func (n teamsWorkflowNotifier) Available() bool {
	url, err := n.url()
	if err != nil {
		n.log.failure("Teams Workflow configuration")
	}
	return url != ""
}

func (n teamsWorkflowNotifier) Notify(ctx context.Context, notice channel.OwnerNotice) error {
	url, err := n.url()
	if err != nil {
		return err
	}
	return chteams.NewWorkflowNotifier(url, n.client).Notify(ctx, notice)
}

func (n teamsWorkflowNotifier) url() (string, error) {
	setting, err := readWorkflow(n.st)
	if err != nil || !setting.Enabled {
		return "", err
	}
	return chteams.ReadWebhookURLFile(setting.WebhookURLFile)
}
