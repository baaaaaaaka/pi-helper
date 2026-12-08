package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
)

func configureTeamsCLIForTest(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	state := filepath.Join(root, "state")
	t.Setenv("PIH_STATE_DIR", state)
	t.Setenv("PIH_TEAMS_AUTH_CONFIG", filepath.Join(root, "auth.sqlite"))
	t.Setenv("PIH_TEAMS_FULL_TENANT_ID", "tenant")
	t.Setenv("PIH_TEAMS_FULL_CLIENT_ID", "client")
	t.Setenv("PIH_TEAMS_READ_CLIENT_ID", "client")
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(root, "run"))
	cache := filepath.Join(root, "tokens.sqlite")
	t.Setenv("PIH_TEAMS_FULL_TOKEN_CACHE", cache)
	if err := chteams.WriteTokenCache(chteams.TokenLocation{Database: cache, Slot: "full"}, chteams.TokenCache{RefreshToken: "fixture"}); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestTeamsNewCoreWorkflowConfig(t *testing.T) {
	root := configureTeamsCLIForTest(t)
	secret := filepath.Join(root, "webhook-url")
	if err := os.WriteFile(secret, []byte("https://example.invalid/workflows/hook\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := newRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"teams", "workflow"}, args...))
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatalf("workflow %v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}
	if got := run("status"); !strings.Contains(got, "Teams workflow notifications: disabled") {
		t.Fatalf("status before enable = %q", got)
	}
	if got := run("enable", "--webhook-url-file", secret); !strings.Contains(got, "Teams workflow notifications enabled.") || !strings.Contains(got, "configured (ok)") {
		t.Fatalf("enable = %q", got)
	}
	if got := run("status"); !strings.Contains(got, "notifications: enabled") || !strings.Contains(got, "Webhook URL file: configured (ok)") ||
		strings.Contains(got, "example.invalid") {
		t.Fatalf("status with saved configuration = %q", got)
	}
	if got := run("disable"); !strings.Contains(got, "Teams workflow notifications disabled.") {
		t.Fatalf("disable = %q", got)
	}
	if got := run("status"); !strings.Contains(got, "Teams workflow notifications: disabled") {
		t.Fatalf("status after disable = %q", got)
	}
}
