package pi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type fakeNPM struct {
	failure  error
	prefixes []string
	calls    []string
}

func (n *fakeNPM) Latest(context.Context, Runtime) (string, error) {
	return "1.8.2", nil
}

func (n *fakeNPM) Install(_ context.Context, _ Runtime, prefix, version string) error {
	n.calls = append(n.calls, version)
	n.prefixes = append(n.prefixes, prefix)
	if n.failure != nil {
		return n.failure
	}
	entry := entryPath(prefix)
	if err := os.MkdirAll(filepath.Dir(entry), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(filepath.Dir(entry)), "index.js"), []byte(version), 0600); err != nil {
		return err
	}
	return os.WriteFile(entry, []byte(version), 0600)
}

type fakeGate struct {
	events []string
}

func (g *fakeGate) Drain(context.Context) (func(), error) {
	g.events = append(g.events, "drain")
	return func() { g.events = append(g.events, "resume") }, nil
}

func TestTwoUpgradesAndCollectAfterRelease(t *testing.T) {
	root := t.TempDir()
	npm, gate := &fakeNPM{}, &fakeGate{}
	m := testManager(root, npm, gate)
	publish(t, m, "1.8.0")
	old := acquire(t, m)
	publish(t, m, "1.8.1")
	publish(t, m, "")
	current := acquire(t, m)
	if current.Version != "1.8.2" {
		t.Fatalf("current version: %s", current.Version)
	}
	if got, err := os.ReadFile(old.Entry); err != nil || string(got) != "1.8.0" {
		t.Fatalf("old launch: %q, %v", got, err)
	}
	want := []string{"drain", "resume", "drain", "resume", "drain", "resume"}
	if !reflect.DeepEqual(gate.events, want) {
		t.Fatalf("gate events: %v", gate.events)
	}
	collector := testManager(root, &fakeNPM{}, &fakeGate{})
	collect(t, collector)
	expectVersion(t, root, "1.8.0", true)
	expectVersion(t, root, "1.8.1", false)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	collect(t, collector)
	expectVersion(t, root, "1.8.0", false)
	expectVersion(t, root, "1.8.2", true)
}

func TestUpgradeFailureAndRollback(t *testing.T) {
	root := t.TempDir()
	npm := &fakeNPM{}
	m := testManager(root, npm, &fakeGate{})
	publish(t, m, "1.8.0")
	save := acquire(t, m)
	publish(t, m, "1.8.1")
	npm.failure = errors.New("npm failed")
	if _, err := m.Upgrade(context.Background(), "1.9.0"); !errors.Is(err, npm.failure) {
		t.Fatalf("install failure: %v", err)
	}
	if got := acquire(t, m); got.Version != "1.8.1" {
		t.Fatalf("failed install switched to %s", got.Version)
	}
	expectVersion(t, root, "1.9.0", false)
	publish(t, m, "1.8.0")
	if got := acquire(t, m); got.Version != save.Version {
		t.Fatalf("rollback switched to %s", got.Version)
	}
	if len(npm.calls) != 3 {
		t.Fatalf("rollback installed again: %v", npm.calls)
	}
}

func testManager(root string, npm NPM, gate Gate) *Manager {
	return &Manager{Root: root, NPM: npm, Gate: gate, Node: NodeResolver{
		SystemNode: filepath.Join(root, "node"), SystemNPM: filepath.Join(root, "npm-cli.js"),
		Version: func(context.Context, string) (string, error) { return "v22.19.0", nil },
	}}
}

func acquire(t *testing.T, m *Manager) *Launch {
	t.Helper()
	got, err := m.AcquireCurrent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := got.Close(); err != nil {
			t.Error(err)
		}
	})
	return got
}

func publish(t *testing.T, m *Manager, version string) {
	t.Helper()
	if _, err := m.Upgrade(context.Background(), version); err != nil {
		t.Fatal(err)
	}
}

func collect(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.Collect(); err != nil {
		t.Fatal(err)
	}
}

func expectVersion(t *testing.T, root, version string, present bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(root, "versions", version))
	if (present && err != nil) || (!present && !errors.Is(err, os.ErrNotExist)) {
		t.Fatalf("version %s, want present=%t: %v", version, present, err)
	}
}

func TestSameVersionRepairsMissingEntry(t *testing.T) {
	npm := &fakeNPM{}
	m := testManager(t.TempDir(), npm, &fakeGate{})
	const version = "1.8.2"
	publish(t, m, version)
	if err := os.Remove(entryPath(m.versionDir(version))); err != nil {
		t.Fatal(err)
	}
	publish(t, m, version)
	if got := acquire(t, m); got.Version != version || len(npm.calls) != 2 {
		t.Fatalf("active version %s, installs %v", got.Version, npm.calls)
	}
}

func TestUpgradeCollectsUnusedVersionsAndCloseCollectsLastReference(t *testing.T) {
	root := t.TempDir()
	m := testManager(root, &fakeNPM{}, &fakeGate{})
	publish(t, m, "1.8.0")
	old := acquire(t, m)
	publish(t, m, "1.8.1")
	publish(t, m, "1.8.2")
	publish(t, m, "1.8.3")
	expectVersion(t, root, "1.8.0", true)
	expectVersion(t, root, "1.8.1", false)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	expectVersion(t, root, "1.8.0", false)
	expectVersion(t, root, "1.8.3", true)
}

func TestSameVersionRepairsMissingSDK(t *testing.T) {
	npm := &fakeNPM{}
	m := testManager(t.TempDir(), npm, &fakeGate{})
	const version = "1.8.2"
	publish(t, m, version)
	sdk := filepath.Join(filepath.Dir(filepath.Dir(entryPath(m.versionDir(version)))), "index.js")
	if err := os.Remove(sdk); err != nil {
		t.Fatal(err)
	}
	publish(t, m, version)
	if _, err := os.Stat(sdk); err != nil || len(npm.calls) != 2 {
		t.Fatalf("SDK after repair = %v, installs %v", err, npm.calls)
	}
}

func TestNPMRetriesUseIsolatedPrefixes(t *testing.T) {
	npm := &fakeNPM{failure: errors.New("installer interrupted")}
	m := testManager(t.TempDir(), npm, &fakeGate{})
	const version = "1.8.2"
	if _, err := m.Upgrade(t.Context(), version); !errors.Is(err, npm.failure) {
		t.Fatalf("first attempt: %v", err)
	}
	npm.failure = nil
	publish(t, m, version)
	if len(npm.prefixes) != 2 {
		t.Fatalf("npm prefixes: %q", npm.prefixes)
	}
	oldEntry := entryPath(npm.prefixes[0])
	if err := os.MkdirAll(filepath.Dir(oldEntry), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldEntry, []byte("late npm write"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := entryPath(m.versionDir(version))
	if body, err := os.ReadFile(entry); err != nil || string(body) != version {
		t.Fatalf("installed CLI after late write = %q, %v", body, err)
	}
	collect(t, m)
	if _, err := os.Stat(npm.prefixes[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned npm stage: %v", err)
	}
}
