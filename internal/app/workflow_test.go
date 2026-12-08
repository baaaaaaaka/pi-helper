package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func workflowFixture(t *testing.T) (*teamsWorkflowNotifier, exchange.WorkflowRequest) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "core.sqlite")
	keyFile := filepath.Join(dir, "webhook")
	if err := os.WriteFile(keyFile, []byte("https://workflow.example.test/card\n"), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := st.Acquire(store.Ident{Host: "owner", PID: 1}); err != nil {
		t.Fatal(err)
	}
	mail, err := exchange.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mail.Close(); err != nil {
			t.Error(err)
		}
	})

	return &teamsWorkflowNotifier{st: st, mail: mail, dir: dir},
		exchange.WorkflowRequest{Enabled: true, WebhookURLFile: keyFile}
}

func TestWorkflowMailboxAppliesAndAcknowledges(t *testing.T) {
	notifier, want := workflowFixture(t)
	for _, req := range []exchange.WorkflowRequest{want, {}} {
		if err := notifier.mail.SetWorkflow("change", req); err != nil {
			t.Fatal(err)
		}
		if err := notifier.applyPending(); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadWorkflow(notifier.st); err != nil || got != req {
			t.Fatalf("stored workflow = %+v, %v; want %+v", got, err, req)
		}
		if got := notifier.Available(); got != req.Enabled {
			t.Fatalf("notifier available = %v, want %v", got, req.Enabled)
		}
		if _, _, pending, err := notifier.mail.Workflow(); pending || err != nil {
			t.Fatalf("pending after apply = %v, %v", pending, err)
		}
	}
}

func TestWorkflowChatOverridesEarlierMailboxSetting(t *testing.T) {
	notifier, want := workflowFixture(t)
	const chatURL = "https://workflow.example.test/chat"
	if err := notifier.mail.SetWorkflow("before-chat", want); err != nil {
		t.Fatal(err)
	}
	if err := notifier.SetWebhook(chatURL); err != nil {
		t.Fatal(err)
	}
	if got, err := notifier.url(); err != nil || got != chatURL {
		t.Fatalf("webhook after chat command = %q, %v", got, err)
	}
	if _, _, pending, err := notifier.mail.Workflow(); pending || err != nil {
		t.Fatalf("older mailbox request remains = %v, %v", pending, err)
	}
	info, err := os.Stat(filepath.Join(notifier.dir, workflowChatSecretName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("chat secret permissions: %v, %v", info, err)
	}
	if err := notifier.DisableWebhook(); err != nil || notifier.Available() {
		t.Fatalf("disable webhook: %v", err)
	}
}

func TestTeamsStatusCacheRefreshesAndExpires(t *testing.T) {
	notifier, workflow := workflowFixture(t)
	st := notifier.st
	r := teamsRuntime{cfg: &TeamsConfig{Domain: "test"}}
	var cached teamsStatusCache
	now := time.Unix(1000, 0).UTC()
	expiry := now.Add(time.Minute)
	if err := st.Update(func(tx *store.Tx) error {
		return tx.SetGate(store.AccountReadGate("teams"), expiry.UnixMilli(), "429")
	}); err != nil {
		t.Fatal(err)
	}
	status, err := r.cachedTeamsStatus(st, &cached, 1, now)
	if err != nil || status.ReadGateUntil != expiry || status.Workflow.Enabled {
		t.Fatalf("first Teams status: %+v, %v", status, err)
	}
	status, err = r.cachedTeamsStatus(st, &cached, 1, expiry)
	if err != nil || !status.ReadGateUntil.IsZero() || cached.status.ReadGateUntil != expiry {
		t.Fatalf("expired gate: %+v, %v", status, err)
	}
	if err := writeWorkflow(st, workflow); err != nil {
		t.Fatal(err)
	}
	status, err = r.cachedTeamsStatus(st, &cached, 1, expiry)
	if err != nil || status.Workflow != workflow || !cached.status.ReadGateUntil.IsZero() {
		t.Fatalf("Teams status after commit: %+v, %v", status, err)
	}
}
