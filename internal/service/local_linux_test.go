package service

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"
)

type readyChan chan byte

func (r readyChan) Write(p []byte) (int, error) { r <- p[0]; return len(p), nil }

func TestLocalSupervisorSingletonAndStop(t *testing.T) {
	state := t.TempDir()
	m, err := New(Config{GOOS: "linux", Home: state, ConfigDir: state, StateDir: state, Backend: LocalSupervisor})
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Executable: filepath.Join(state, "fake-pih"), WorkingDir: state}
	if _, err := m.Install(t.Context(), spec, Prompt{}); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	exited := make(chan struct{})
	m.child = func(ctx context.Context, _ Spec, _ io.Writer) error {
		close(entered)
		<-ctx.Done()
		close(exited)
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(readyChan, 1)
	done := make(chan error, 1)
	go func() { done <- m.Supervise(ctx, ready) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("supervisor exited before ready: %v", err)
	}
	<-entered
	if err := m.Supervise(t.Context(), io.Discard); err == nil {
		t.Fatal("second supervisor acquired the daemon")
	}
	if b, err := m.Install(t.Context(), spec, Prompt{}); err != nil || b != LocalSupervisor {
		t.Fatalf("repeat install = %s, %v", b, err)
	}
	if _, err := m.Run(t.Context(), Start); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Run(t.Context(), Stop); err != nil {
		t.Fatal(err)
	}
	<-exited
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := m.Uninstall(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestLocalSupervisorRestartDelayIsScheduledAndCancellable(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	want := []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second}
	var count int
	run := func() error { return errors.New("child exited") }
	now := func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) }
	wait := func(ctx context.Context, delay time.Duration) error {
		if count >= len(want) || delay != want[count] {
			t.Fatalf("restart %d delay %s", count, delay)
		}
		count++
		if count == len(want) {
			cancel()
		}
		return ctx.Err()
	}
	if err := runLocalLoop(ctx, run, io.Discard, now, wait); err != nil || count != len(want) {
		t.Fatalf("restart loop count %d, error %v", count, err)
	}
}

func TestLocalSupervisorWaitsForOldRuntimeBeforeRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ticks := make(chan time.Time, 1)
	childDone := make(chan error)
	checked := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- watchLocalRuntime(ctx, cancel, childDone, ticks, "/old/pih", func() (string, error) {
			close(checked)
			return "/new/pih", nil
		}, io.Discard)
	}()
	ticks <- time.Time{}
	<-checked
	<-ctx.Done()
	select {
	case err := <-done:
		t.Fatalf("returned before child exited: %v", err)
	default:
	}
	childDone <- nil
	if err := <-done; daemonRestartDelay(err, 5) != localRestartDelay {
		t.Fatalf("runtime change should restart promptly, got %v", err)
	}
}

func TestLocalSupervisorKeepsChildAfterManualRuntimeActivation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ticks := make(chan time.Time, 1)
	childDone := make(chan error, 1)
	checked := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- watchLocalRuntime(ctx, cancel, childDone, ticks, "/old/pih", func() (string, error) {
			close(checked)
			return "", nil
		}, io.Discard)
	}()
	ticks <- time.Time{}
	<-checked
	childDone <- nil
	if err := <-done; err != nil || ctx.Err() != nil {
		t.Fatalf("runtime watcher interrupted the child: %v, %v", err, ctx.Err())
	}
}
