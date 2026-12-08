package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestTeamsPiChildEnvUsesInstalledEntry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "安装 with spaces")
	entry := filepath.Join(dir, "pih")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("inert fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, test := range [...]struct{ name, installed string }{{"standalone", ""}, {"managed", entry}} {
		t.Run(test.name, func(t *testing.T) {
			env, err := teamsPiChildEnv(os.Getpid(), test.installed, func() (string, error) {
				if test.installed != "" {
					t.Fatal("the owning launcher already supplied the entry")
				}
				return entry, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			checkChildEnv(t, env, map[string]string{
				"PIH_CLI_PATH": entry, "PIH_CLI_DIR": dir, "PIH_TEAMS_CHILD": "1",
				"PIH_TEAMS_PARENT_PID": strconv.Itoa(os.Getpid()),
			})
		})
	}
}

func TestTeamsPiChildEnvKeepsGuardOnUnresolvedExecutable(t *testing.T) {
	missing := errors.New("no executable")
	env, err := teamsPiChildEnv(os.Getpid(), "", func() (string, error) {
		return "", missing
	})
	if !errors.Is(err, missing) {
		t.Fatalf("CLI resolution error = %v, want %v", err, missing)
	}
	checkChildEnv(t, env, map[string]string{
		"PIH_CLI_PATH": "", "PIH_CLI_DIR": "", "PIH_TEAMS_CHILD": "1",
		"PIH_TEAMS_PARENT_PID": strconv.Itoa(os.Getpid()),
	})
}

func TestTeamsPiChildEnvDoesNotFallbackFromMissingManagedEntry(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "removed installation", "pih")
	env, err := teamsPiChildEnv(os.Getpid(), entry, func() (string, error) {
		t.Fatal("managed helper must not export an immutable binary as its installation entry")
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	checkChildEnv(t, env, map[string]string{
		"PIH_CLI_PATH": entry, "PIH_CLI_DIR": filepath.Dir(entry), "PIH_TEAMS_CHILD": "1",
		"PIH_TEAMS_PARENT_PID": strconv.Itoa(os.Getpid()),
	})
}

func checkChildEnv(t *testing.T, values []string, want map[string]string) {
	t.Helper()
	cmd := exec.Cmd{Env: append([]string{"PIH_CLI_PATH=other", "PIH_TEAMS_CHILD=0"}, values...)}
	got := make(map[string]string)
	for _, value := range cmd.Environ() {
		key, data, _ := strings.Cut(value, "=")
		got[key] = data
	}
	for key, value := range want {
		if actual, ok := got[key]; !ok || actual != value {
			t.Errorf("%s = %q (present: %v), want %q", key, actual, ok, value)
		}
	}
}
