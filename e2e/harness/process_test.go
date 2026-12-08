//go:build !windows

package harness

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const procChildEnv = "E2E_PROCSUT_CHILD"

// TestProcessSUTChild is the child process of the ProcessSUT tests (it does
// nothing in a normal run).
func TestProcessSUTChild(t *testing.T) {
	mode := os.Getenv(procChildEnv)
	if mode == "" {
		t.Skip("child process only")
	}
	marker := filepath.Join(os.Getenv("E2E_PROCSUT_DIR"), "started-once")
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, syscall.SIGTERM)
	switch mode {
	case "restart-once":
		if _, err := os.Stat(marker); err != nil {
			if err := os.WriteFile(marker, []byte("1"), 0o600); err != nil {
				t.Fatal(err)
			}
			os.Exit(ServiceRestartExitCode)
		}
	case "always-restart":
		os.Exit(ServiceRestartExitCode)
	}
	if _, err := fmt.Println("ready"); err != nil {
		t.Fatal(err)
	}
	<-stopped
	os.Exit(0)
}

func childSUT(t *testing.T, mode string) (*ProcessSUT, <-chan func(), <-chan struct{}) {
	restarts := make(chan func(), 1)
	ready := make(chan struct{})
	dir := t.TempDir()
	return NewProcessSUT(SUTConfig{}, ProcessSpec{
		ScheduleRestart: func(restart func()) { restarts <- restart },
		ObserveLine: func(line string) {
			if line == "ready" {
				close(ready)
			}
		},
		Name: "child", Binary: os.Args[0], Args: []string{"-test.run=^TestProcessSUTChild$"}, Dir: dir,
		Env: func(string) []string {
			return []string{procChildEnv + "=" + mode, "E2E_PROCSUT_DIR=" + dir, "PATH=" + os.Getenv("PATH")}
		},
	}), restarts, ready
}

func awaitRestart(t *testing.T, ready <-chan func()) func() {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	select {
	case cb := <-ready:
		return cb
	case <-ctx.Done():
		t.Fatal("service restart was not scheduled")
		return nil
	}
}

func TestProcessSUTServiceRestart(t *testing.T) {
	s, ready, running := childSUT(t, "restart-once")
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.Crash(context.Background())
	awaitRestart(t, ready)()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	select {
	case <-running:
	case <-ctx.Done():
		t.Fatal("replacement did not reach ready")
	}
	if s.Instance() != "child-2" {
		t.Fatalf("no service restart: instance %q, output:\n%s", s.Instance(), s.Output())
	}
	if !s.Running() || s.ExitErr() != nil || s.ServiceRestarts() != 1 {
		t.Fatalf("running=%v exitErr=%v restarts=%d\n%s", s.Running(), s.ExitErr(), s.ServiceRestarts(), s.Output())
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.Running() {
		t.Fatal("still running after Stop")
	}
}

func TestProcessSUTStopCancelsPendingRestart(t *testing.T) {
	s, ready, _ := childSUT(t, "always-restart")
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	restart := awaitRestart(t, ready)
	if !s.Running() {
		t.Fatal("a pending service restart must count as running")
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	restart()
	if s.Running() || s.Instance() != "child-1" || s.ServiceRestarts() != 0 {
		t.Fatalf("restart not cancelled: running=%v instance=%s restarts=%d\n%s", s.Running(), s.Instance(), s.ServiceRestarts(), s.Output())
	}
}
