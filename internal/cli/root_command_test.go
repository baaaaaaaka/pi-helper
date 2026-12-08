package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestCommandExitAndOutput(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--help"}, 0, "pih [profile]"},
		{[]string{"--version"}, 0, "pih version"},
		{[]string{"selftest", "--config", t.TempDir() + "/config.sqlite"}, 0, "selftest: ok"},
		{[]string{"teams", "listen", "--help"}, 0, "Poll Teams chats and route session messages to Pi"},
		{[]string{"teams"}, 0, "Available Commands"},
		{[]string{"teams", "service"}, 0, "Available Commands"},
		{[]string{"app"}, 1, "unknown command"},
		{[]string{"--upgrade-codex-app"}, 1, "unknown flag"},
		{[]string{"skills", "migrate"}, 1, "unknown command"},
		{[]string{"teams", "recover"}, 1, "unknown command"},
		{[]string{"teams", "migrate"}, 1, "unknown command"},
		{[]string{"run", "--aaa"}, 1, "unknown flag"},
		{[]string{"run", "a", "b"}, 1, "unexpected args before -- (only profile is allowed)"},
		{[]string{"--upgrade-pi-path", "/pi"}, 1, "--upgrade-pi-path requires --upgrade-pi"},
		{[]string{"provider", "add"}, 1, "accepts 1 arg(s), received 0"},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			var out bytes.Buffer
			code := Execute(t.Context(), c.args, strings.NewReader(""), &out, &out)
			if code != c.code || !strings.Contains(out.String(), c.want) {
				t.Fatalf("exit %d, output %q; want exit %d and %q", code, &out, c.code, c.want)
			}
		})
	}
}
