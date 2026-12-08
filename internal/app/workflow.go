package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	workflowEnabled        = "workflow_enabled"
	workflowURLFile        = "workflow_webhook_url_file"
	workflowChatSecretName = "workflow-webhook-url"
)

// ReadWorkflow reads the current setting from the owner database.
func ReadWorkflow(st *store.Store) (setting exchange.WorkflowRequest, err error) {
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
	if err := writeWorkflow(st, req); err != nil {
		return err
	}
	// A newer request may have arrived while the business store was updated.
	return mail.ClearWorkflow(rev)
}

func writeWorkflow(st *store.Store, req exchange.WorkflowRequest) error {
	return st.Update(func(tx *store.Tx) error {
		if req.Enabled {
			if err := tx.SetMeta(workflowURLFile, req.WebhookURLFile); err != nil {
				return err
			}
		}
		return tx.SetMeta(workflowEnabled, fmt.Sprint(req.Enabled))
	})
}

type teamsWorkflowNotifier struct {
	mu     sync.Mutex
	mail   *exchange.Store
	st     *store.Store
	client *http.Client
	log    *diagnostics
	dir    string
}

func (n *teamsWorkflowNotifier) Available() bool {
	url, err := n.url()
	if err != nil {
		n.log.failure("Teams Workflow configuration")
	}
	return url != ""
}

func (n *teamsWorkflowNotifier) Notify(ctx context.Context, notice channel.OwnerNotice) error {
	url, err := n.url()
	if err != nil {
		return err
	}
	return chteams.NewWorkflowNotifier(url, n.client).Notify(ctx, notice)
}

func (n *teamsWorkflowNotifier) url() (string, error) {
	setting, err := ReadWorkflow(n.st)
	if err != nil || !setting.Enabled {
		return "", err
	}
	return chteams.ReadWebhookURLFile(setting.WebhookURLFile)
}

func (n *teamsWorkflowNotifier) WebhookEnabled() (bool, error) {
	setting, err := ReadWorkflow(n.st)
	return setting.Enabled, err
}

func (n *teamsWorkflowNotifier) applyPending() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return applyWorkflowRequest(n.st, n.mail)
}

func (n *teamsWorkflowNotifier) SetWebhook(url string) error {
	url = strings.TrimSpace(url)
	if !chteams.SafeWebhookURL(url) {
		return fmt.Errorf("workflow webhook URL must be an absolute https URL")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := applyWorkflowRequest(n.st, n.mail); err != nil {
		return err
	}
	path := filepath.Join(n.dir, workflowChatSecretName)
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("workflow webhook URL file must not be a symlink")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := atomicFile(path, []byte(url+"\n")); err != nil {
		return err
	}
	if _, err := chteams.ReadWebhookURLFile(path); err != nil {
		return err
	}
	return writeWorkflow(n.st, exchange.WorkflowRequest{Enabled: true, WebhookURLFile: path})
}

func (n *teamsWorkflowNotifier) DisableWebhook() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := applyWorkflowRequest(n.st, n.mail); err != nil {
		return err
	}
	return writeWorkflow(n.st, exchange.WorkflowRequest{})
}
