package self_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/update/self"
)

func fixture(t *testing.T, dir, contents string) string {
	t.Helper()
	return namedFixture(t, dir, contents, contents)
}

func namedFixture(t *testing.T, dir, name, contents string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(contents), 0700); err != nil {
		t.Fatal(err)
	}
	return p
}

func verifyBytes(want string) self.Verify {
	return func(_ context.Context, target self.Runtime) error {
		contents, err := os.ReadFile(target.Path)
		if err != nil {
			return err
		}
		if string(contents) != want {
			return fmt.Errorf("runtime bytes %q, want %q", contents, want)
		}
		return nil
	}
}

func TestUpgradePreservesOpenOldRuntimeAndRollback(t *testing.T) {
	s := self.Store{Root: t.TempDir(), GOOS: runtime.GOOS}
	sources := t.TempDir()
	old, err := s.Install(t.Context(), fixture(t, sources, "old"), "1.0.0", verifyBytes("old"))
	if err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(old.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	next, err := s.Install(t.Context(), fixture(t, sources, "new"), "1.1.0", verifyBytes("new"))
	if err != nil {
		t.Fatal(err)
	}
	if running, err := io.ReadAll(held); err != nil || string(running) != "old" {
		t.Fatalf("open runtime = %q, %v", running, err)
	}
	requireCurrent(t, s, next)
	if recovered, err := s.Rollback(t.Context()); err != nil || recovered != old {
		t.Fatalf("rollback = %+v, %v", recovered, err)
	}
	requireCurrent(t, s, old)
}

func TestStagedFailureConsumesTrialAndLeavesGoodActive(t *testing.T) {
	s := self.Store{Root: t.TempDir(), GOOS: runtime.GOOS}
	source := t.TempDir()
	good, err := s.Install(t.Context(), fixture(t, source, "good"), "1.0.0", verifyBytes("good"))
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := s.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	candidate := fixture(t, source, "bad")
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("bad")))
	if err := s.Stage(t.Context(), baseline, candidate, "1.1.0", digest); err != nil {
		t.Fatal(err)
	}
	if err := s.Stage(t.Context(), baseline, candidate, "1.1.0", digest); !errors.Is(err, self.ErrStale) {
		t.Fatalf("stale stage = %v", err)
	}
	requireCurrent(t, s, good)
	if recovered, err := s.ActivateStaged(t.Context(), verifyBytes("expected")); err == nil || recovered != good {
		t.Fatalf("failed trial = %+v, %v", recovered, err)
	}
	if recovered, err := s.ActivateStaged(t.Context(), verifyBytes("unexpected extra trial")); err != nil || recovered != good {
		t.Fatalf("second boot = %+v, %v", recovered, err)
	}
	requireCurrent(t, s, good)
	attempted, err := s.Snapshot(t.Context())
	if err != nil || attempted.Trial != self.TrialAttempted {
		t.Fatalf("trial state %+v, %v", attempted, err)
	}
	if err := s.Stage(t.Context(), attempted, candidate, "1.1.0", digest); err != nil {
		t.Fatal(err)
	}
	if recovered, err := s.ActivateStaged(t.Context(), verifyBytes("still no extra trial")); err != nil || recovered != good {
		t.Fatalf("restaged failed boot = %+v, %v", recovered, err)
	}
}

func requireCurrent(t *testing.T, s self.Store, want self.Runtime) {
	t.Helper()
	if got, err := s.Current(t.Context()); got != want || err != nil {
		t.Fatalf("current = %+v, %v, want %+v", got, err, want)
	}
}

func TestInstallReusesIdenticalRuntimeAndBootRecord(t *testing.T) {
	s := self.Store{Root: t.TempDir(), GOOS: runtime.GOOS}
	path := fixture(t, t.TempDir(), "release")
	const version = "1.0.0"
	current, err := s.Install(t.Context(), path, version, verifyBytes("release"))
	if err != nil {
		t.Fatal(err)
	}
	wantName := "pih"
	if runtime.GOOS == "windows" {
		wantName += ".exe"
	}
	if filepath.Base(current.Path) != wantName {
		t.Fatalf("runtime binary = %s", current.Path)
	}
	bootPath := filepath.Join(s.Root, self.BootFile)
	boot, err := os.Stat(bootPath)
	if err != nil {
		t.Fatal(err)
	}
	fail := func(context.Context, self.Runtime) error { return errors.New("same release probed again") }
	if got, err := s.Install(t.Context(), path, version, fail); err != nil || got != current {
		t.Fatalf("repeat install = %+v, %v", got, err)
	}
	after, err := os.Stat(bootPath)
	if err != nil || !os.SameFile(boot, after) {
		t.Fatalf("identical install rewrote the boot record: %v", err)
	}
}

func TestFailedManualInstallCanRetryWithValidBinary(t *testing.T) {
	s := self.Store{Root: t.TempDir(), GOOS: runtime.GOOS}
	dir := t.TempDir()
	old, err := s.Install(t.Context(), fixture(t, dir, "old"), "1.0.0", verifyBytes("old"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Install(t.Context(), fixture(t, dir, "bad"), "1.1.0", verifyBytes("good")); err == nil {
		t.Fatal("accepted bad runtime")
	}
	requireCurrent(t, s, old)
	good, err := s.Install(t.Context(), fixture(t, dir, "good"), "1.1.0", verifyBytes("good"))
	if err != nil {
		t.Fatal(err)
	}
	requireCurrent(t, s, good)
}
