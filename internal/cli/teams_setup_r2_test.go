package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestTeamsSetupPrintsSafeChecklistWithoutState(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("APPDATA", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("XDG_STATE_HOME", tmp)

	var out, stderr bytes.Buffer
	if code := Execute(t.Context(), []string{"teams", "setup"}, nil, &out, &stderr); code != 0 {
		t.Fatalf("teams setup exited %d: %s", code, &stderr)
	}
	for _, want := range []string{
		"Teams setup checklist",
		"teams auth",
		"teams doctor --live",
		"teams control",
		"creates this machine's control chat when it first starts",
		"teams service bootstrap",
		"teams service start",
		"teams service doctor",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("setup output missing %q:\n%s", want, &out)
		}
	}
	if _, err := os.Stat(filepath.Join(tmp, "pih")); !os.IsNotExist(err) {
		t.Fatalf("teams setup should not create state, stat err = %v", err)
	}
	for _, match := range regexp.MustCompile("\x60pih (.+?)\x60").FindAllStringSubmatch(out.String(), -1) {
		args := strings.Fields(match[1])
		cmd, rest, err := newRootCmd().Find(args)
		if err != nil || cmd == nil || !cmd.Runnable() {
			t.Fatalf("unknown checklist command %q: %v", match[0], err)
		}
		if err := cmd.ParseFlags(rest); err != nil {
			t.Fatalf("invalid checklist command %q: %v", match[0], err)
		}
		if err := cmd.ValidateArgs(cmd.Flags().Args()); err != nil {
			t.Fatalf("invalid checklist arguments %q: %v", match[0], err)
		}
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "--") {
			t.Fatalf("unrecognized checklist command %q", match[0])
		}
	}
	if !strings.Contains(out.String(), "run `pih teams auth` once") {
		t.Fatalf("checklist must use the primary sign-in command: %s", &out)
	}
}
