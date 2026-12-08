package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestWorkflowMailboxAppliesAndAcknowledges(t *testing.T) {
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
	defer st.Close()
	if _, err := st.Acquire(store.Ident{Host: "owner", PID: 1}); err != nil {
		t.Fatal(err)
	}
	mail, err := exchange.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer mail.Close()
	notifier := teamsWorkflowNotifier{st: st}
	want := exchange.WorkflowRequest{Enabled: true, WebhookURLFile: keyFile}
	for _, req := range []exchange.WorkflowRequest{want, {}} {
		if err := mail.SetWorkflow("change", req); err != nil {
			t.Fatal(err)
		}
		if err := applyWorkflowRequest(st, mail); err != nil {
			t.Fatal(err)
		}
		if got, err := readWorkflow(st); err != nil || got != req {
			t.Fatalf("stored workflow = %+v, %v; want %+v", got, err, req)
		}
		if got := notifier.Available(); got != req.Enabled {
			t.Fatalf("notifier available = %v, want %v", got, req.Enabled)
		}
		if _, _, pending, err := mail.Workflow(); pending || err != nil {
			t.Fatalf("pending after apply = %v, %v", pending, err)
		}
	}
}
