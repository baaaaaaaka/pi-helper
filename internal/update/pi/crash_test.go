package pi

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
)

const (
	crashRoot  = "PIH_M13_TEST_CRASH_ROOT"
	crashPhase = "PIH_M13_TEST_CRASH_PHASE"
)

type blockedNPM struct{ fakeNPM }

func (n *blockedNPM) Install(ctx context.Context, r Runtime, prefix, version string) error {
	if err := n.fakeNPM.Install(ctx, r, prefix, version); err != nil {
		return err
	}
	return waitForKill()
}

type blockedGate struct{}

func (blockedGate) Drain(context.Context) (func(), error) {
	return nil, waitForKill()
}

func waitForKill() error {
	if _, err := os.Stdout.Write([]byte{1}); err != nil {
		return err
	}
	// The parent keeps stdin open until it kills this test helper.
	var x [1]byte
	_, err := io.ReadFull(os.Stdin, x[:])
	return err
}

func TestUpgradeKilledBeforePublication(t *testing.T) {
	if root := os.Getenv(crashRoot); root != "" {
		npm, gate := NPM(&fakeNPM{}), Gate(blockedGate{})
		if os.Getenv(crashPhase) == "install" {
			npm, gate = &blockedNPM{}, &fakeGate{}
		}
		publish(t, testManager(root, npm, gate), "1.8.1")
		return
	}
	t.Run("during install", func(t *testing.T) { testUpgradeRecovery(t, "install", 2) })
	t.Run("after install", func(t *testing.T) { testUpgradeRecovery(t, "publish", 1) })
}

func testUpgradeRecovery(t *testing.T, phase string, installs int) {
	t.Helper()
	root := t.TempDir()
	npm := &fakeNPM{}
	m := testManager(root, npm, &fakeGate{})
	publish(t, m, "1.8.0")
	killInstaller(t, root, phase)
	if current := acquire(t, m); current.Version != "1.8.0" {
		t.Fatalf("interrupted upgrade exposed version %s", current.Version)
	}
	publish(t, m, "1.8.1")
	if len(npm.calls) != installs {
		t.Fatalf("recovery invoked npm %d times, want %d: %v", len(npm.calls), installs, npm.calls)
	}
	if current := acquire(t, m); current.Version != "1.8.1" {
		t.Fatalf("recovery switched to %s", current.Version)
	}
}

func killInstaller(t *testing.T, root, phase string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestUpgradeKilledBeforePublication$")
	cmd.Env = append(cmd.Environ(), crashRoot+"="+root, crashPhase+"="+phase)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var ready [1]byte
	_, readErr := io.ReadFull(out, ready[:])
	killErr := cmd.Process.Kill()
	var exit *exec.ExitError
	if waitErr := cmd.Wait(); readErr != nil || ready[0] != 1 || killErr != nil || !errors.As(waitErr, &exit) {
		t.Fatalf("installer did not reach kill barrier: %v, %v, %v", readErr, killErr, waitErr)
	}
}
