//go:build unix

package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkflowChatSecretMode(t *testing.T) {
	notifier, _ := workflowFixture(t)
	testOK(t, notifier.SetWebhook("https://workflow.example.test/chat"))
	info, err := os.Stat(filepath.Join(notifier.dir, workflowChatSecretName))
	testOK(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("chat secret permissions = %o, want 600", info.Mode().Perm())
	}
}
