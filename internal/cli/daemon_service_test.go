package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/service"
	"github.com/baaaaaaaka/pi-helper/internal/update/self"
	"github.com/spf13/cobra"
)

func TestTeamsBootstrapEnablesService(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd fixture")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	calls := filepath.Join(root, "calls")
	writePiLaunchFixture(t, filepath.Join(bin, "systemctl"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$PIH_TEST_CALLS\"\n", 0o700)
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("PIH_CONFIG", filepath.Join(root, "config", "config.sqlite"))
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PIH_TEST_CALLS", calls)
	var out bytes.Buffer
	if code := Execute(t.Context(), []string{"teams", "service", "bootstrap"}, strings.NewReader(""), &out, &out); code != 0 {
		t.Fatalf("bootstrap exit %d: %s", code, &out)
	}
	got, err := os.ReadFile(calls)
	want := "--user show-environment\n--user daemon-reload\n--user enable pih-teams.service\n"
	if err != nil || string(got) != want {
		t.Fatalf("systemctl calls = %q, %v; want %q", got, err, want)
	}
}

func TestWSLStartupCommandAcceptsStateDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PIH_TEAMS_STARTUP_KICK", "1")
	t.Setenv("PIH_TEAMS_FULL_TENANT_ID", "")
	t.Setenv("PIH_STATE_DIR", filepath.Join(root, "pi-state"))
	var out bytes.Buffer
	// A relative path must reach Manager validation before any service call.
	args := []string{"teams", "service", "start", "--state-dir", "relative"}
	if code := Execute(t.Context(), args, strings.NewReader(""), &out, &out); code != 1 || !strings.Contains(out.String(), "requires absolute home, config and host-local state directories") {
		t.Fatalf("start exit %d: %s", code, &out)
	}
}

func TestManualRuntimeActivationWaitsForServiceStart(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.sqlite")
	spec := service.Spec{Executable: "stable", Environment: map[string]string{"PIH_CONFIG": config}}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	store := platformRuntimeStore(config, runtime.GOOS, runtime.GOARCH)
	installed, err := store.Install(t.Context(), exe, "1.2.3", func(context.Context, self.Runtime) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if watched, err := watchServiceRuntime(t.Context(), spec); watched != "" || err != nil {
		t.Fatalf("running child observed path %q, %v", watched, err)
	}
	if selected, err := resolveServiceRuntime(t.Context(), spec); selected != installed.Path || err != nil {
		t.Fatalf("next child selected %q, %v; want %q", selected, err, installed.Path)
	}
}

func TestDarwinServiceKeepsInteractiveNodePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "homebrew", "bin")
	t.Setenv("PATH", path)
	spec, err := (&rootOptions{}).daemonServiceSpec("darwin")
	if err != nil || spec.Environment["PATH"] != path {
		t.Fatalf("LaunchAgent PATH = %q, %v", spec.Environment["PATH"], err)
	}
}

func TestTeamsStartPropagatesBackendFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd fixture")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	config := filepath.Join(root, "config")
	writePiLaunchFixture(t, filepath.Join(bin, "systemctl"), `#!/bin/sh
case "$2" in
 show) printf 'inactive\n';;
 start) printf 'fixture service failed\n'; exit 1;;
esac
`, 0o700)
	writePiLaunchFixture(t, filepath.Join(config, "systemd", "user", "pih-teams.service"), "", 0o600)
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd := new(cobra.Command)
	cmd.SetContext(t.Context())
	cmd.SetOut(io.Discard)
	handled, err := (&rootOptions{}).teamsStartService(cmd)
	if !handled || err == nil || !strings.Contains(err.Error(), "fixture service failed") {
		t.Fatalf("teams start handled=%t, error=%v", handled, err)
	}
}
