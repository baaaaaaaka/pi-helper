package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
)

func TestTeamsManagementRefusesTeamsChild(t *testing.T) {
	t.Setenv("PIH_TEAMS_CHILD", "1")
	for _, c := range []struct {
		argv   []string
		advice string
	}{
		{[]string{"teams", "stop"}, "shutdown"},
		{[]string{"teams", "pause", "reason"}, "shutdown"},
		{[]string{"teams", "service", "restart"}, "helper restart now"},
		{[]string{"upgrade"}, "helper update now"},
	} {
		t.Run(strings.Join(c.argv, " "), func(t *testing.T) {
			var out, stderr bytes.Buffer
			code := Execute(t.Context(), c.argv, bytes.NewReader(nil), &out, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), "refusing to") ||
				!strings.Contains(stderr.String(), c.advice) || !strings.Contains(stderr.String(), "control chat") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
			}
		})
	}
}

func TestTeamsRunRefusesUnsafeScopesBeforeStartingDaemon(t *testing.T) {
	path := filepath.Join(t.TempDir(), "teams-auth.sqlite")
	t.Setenv("PIH_TEAMS_AUTH_CONFIG", path)
	t.Setenv("PIH_TEAMS_FULL_TENANT_ID", "test-tenant")
	t.Setenv("PIH_TEAMS_FULL_CLIENT_ID", "test-client")
	t.Setenv("PIH_TEAMS_FULL_SCOPES", "")
	t.Setenv("PIH_TEAMS_ALLOW_UNSAFE_SCOPES", "")
	if err := chteams.UpdateAuthConfig(path, map[string]string{"scopes": "User.Read Mail.Read"}); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	code := Execute(t.Context(), []string{"teams", "run"}, bytes.NewReader(nil), &out, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "unexpected Teams Graph scope(s): Mail.Read") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
	}
}

func TestTeamsRunRejectsNonpositivePollInterval(t *testing.T) {
	for _, interval := range []string{"0s", "-1s"} {
		t.Run(interval, func(t *testing.T) {
			var out, stderr bytes.Buffer
			code := Execute(t.Context(), []string{"teams", "run", "--interval", interval}, bytes.NewReader(nil), &out, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), "--interval must be positive") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
			}
		})
	}
}
