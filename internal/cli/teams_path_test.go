package cli

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/app"
)

func TestTeamsPathExplicitAndModeCommandsPersistPolicy(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.sqlite")
	path := "/custom/bin" + string(os.PathListSeparator) + "/usr/bin"
	runTeamsPath(t, configPath, "explicit", path)
	cfg, err := app.LoadTeamsPath(t.Context(), app.TeamsPathConfig(configPath))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != app.ExplicitPath || cfg.Path != path {
		t.Fatalf("explicit policy = %#v", cfg)
	}
	for _, mode := range []string{"captured-terminal", "service"} {
		cmd := newRootCmd()
		cmd.SetArgs([]string{"--config", configPath, "teams", "path", "mode", mode})
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		if err := cmd.Execute(); err == nil {
			t.Fatalf("teams path mode %s succeeded, want unknown mode", mode)
		}
	}
	runTeamsPath(t, configPath, "mode", "account-default")
	cfg, err = app.LoadTeamsPath(t.Context(), app.TeamsPathConfig(configPath))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != app.AccountDefault {
		t.Fatalf("mode policy = %#v", cfg)
	}
}

func TestTeamsPathStatusRedactsCompletePathByDefault(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.sqlite")
	path := "/private/project/bin" + string(os.PathListSeparator) + "/usr/bin"
	runTeamsPath(t, configPath, "explicit", path)
	got := runTeamsPath(t, configPath, "status")
	hash := sha256.Sum256([]byte(path))
	if strings.Contains(got, "/private/project") || !strings.Contains(got, fmt.Sprintf("PATH fingerprint: %x", hash[:8])) {
		t.Fatalf("redacted status output:\n%s", got)
	}
	got = runTeamsPath(t, configPath, "status", "--show-path")
	if !strings.Contains(got, path) {
		t.Fatalf("show-path output:\n%s", got)
	}
}

func TestTeamsPathShellRequiresAbsolutePath(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.sqlite")
	cmd := newRootCmd()
	cmd.SetArgs([]string{"--config", configPath, "teams", "path", "shell", "zsh"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err == nil {
		t.Fatal("relative shell override succeeded")
	}
	if _, err := os.Stat(app.TeamsPathConfig(configPath)); !os.IsNotExist(err) {
		t.Fatalf("invalid command should not create config: %v", err)
	}
}

func TestTeamsPathShellDefaultClearsOverride(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.sqlite")
	shell, err := filepath.Abs("zsh")
	if err != nil {
		t.Fatal(err)
	}
	runTeamsPath(t, configPath, "shell", shell)
	runTeamsPath(t, configPath, "shell", "default")
	cfg, err := app.LoadTeamsPath(t.Context(), app.TeamsPathConfig(configPath))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != app.AccountDefault || cfg.Shell != "" {
		t.Fatalf("shell policy = %#v", cfg)
	}
}

func runTeamsPath(t *testing.T, configPath string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--config", configPath, "teams", "path"}, args...))
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute %v: %v\n%s", args, err, out.String())
	}
	return out.String()
}
