package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

func TestShouldSelfRestartPolicy(t *testing.T) {
	base := map[string]string{}
	lookup := func(env map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	}
	if !shouldSelfRestart(t.Context(), daemonRestartExitCode, lookup(base)) {
		t.Fatal("unsupervised exit 75 should self-restart")
	}
	if shouldSelfRestart(t.Context(), 0, lookup(base)) || shouldSelfRestart(t.Context(), 1, lookup(base)) {
		t.Fatal("non-75 exit must not self-restart")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if shouldSelfRestart(canceled, daemonRestartExitCode, lookup(base)) {
		t.Fatal("canceled context must not self-restart")
	}
	for _, blocked := range []map[string]string{
		{serviceManagedEnv: "1"},
		{"PIH_STABLE_ENTRY": "/usr/local/bin/pih"},
		{testseam.Env: "fixture"},
	} {
		if shouldSelfRestart(t.Context(), daemonRestartExitCode, lookup(blocked)) {
			t.Fatalf("env %v must not self-restart", blocked)
		}
	}
}

func TestDaemonServiceSpecMarksServiceManaged(t *testing.T) {
	spec, err := (&rootOptions{}).daemonServiceSpec(runtime.GOOS)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Environment[serviceManagedEnv] != "1" {
		t.Fatalf("%s = %q, want 1", serviceManagedEnv, spec.Environment[serviceManagedEnv])
	}
}

func TestSelfRestartReplacesProcessWithUpdatedEntry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script fixture")
	}
	if entry := os.Getenv("PIH_TEST_SELF_RESTART_ENTRY"); entry != "" {
		// In the child test binary: replace the current process with the updated script.
		os.Exit(selfRestart(context.Background(), entry, []string{"restarted-arg"}))
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "pih")
	const body = "#!/bin/sh\nprintf 'pid=%d arg=%s\\n' \"$$\" \"$1\"\n"
	writePiLaunchFixture(t, script, body, 0o700)

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSelfRestartReplacesProcessWithUpdatedEntry$")
	cmd.Env = append(os.Environ(), "PIH_TEST_SELF_RESTART_ENTRY="+script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child failed: %v\n%s", err, out)
	}
	want := "arg=restarted-arg"
	if !strings.Contains(string(out), want) {
		t.Fatalf("output = %q, want %q", out, want)
	}
}
