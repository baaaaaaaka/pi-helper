package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/update/self"
)

func TestRuntimeHandoffHonorsExplicitConfig(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(root, "other", "config.sqlite")
	t.Setenv("PIH_CONFIG", filepath.Join(root, "default", "config.sqlite"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	store := platformRuntimeStore(want, runtime.GOOS, runtime.GOARCH)
	target, err := store.Install(t.Context(), exe, "1.2.3", func(context.Context, self.Runtime) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--config", want, "--version"}, {"doctor", "--config=" + want}} {
		got, err := activeExecutable(t.Context(), args)
		if err != nil || got != target.Path {
			t.Fatalf("active executable for %q = %q, %v; want %q", args, got, err, target.Path)
		}
	}
	got, err := activeExecutable(t.Context(), []string{"run", "--", "pi", "--config", want})
	if err != nil || got != "" {
		t.Fatalf("forwarded child flag = %q, %v", got, err)
	}
}

func TestRuntimeHandoffSkipsOtherArchitectures(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.sqlite")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ours := platformRuntimeStore(config, runtime.GOOS, runtime.GOARCH)
	otherArch := "arm64"
	if runtime.GOARCH == otherArch {
		otherArch = "amd64"
	}
	other := platformRuntimeStore(config, runtime.GOOS, otherArch)
	if ours.Root == other.Root {
		t.Fatal("architectures share an update root")
	}
	legacy := self.Store{Root: filepath.Dir(ours.Root), GOOS: runtime.GOOS}
	target, err := legacy.Install(t.Context(), exe, "1.2.3", func(context.Context, self.Runtime) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if got, err := currentRuntime(t.Context(), ours, runtime.GOARCH); err != nil || got != target {
		t.Fatalf("native legacy runtime = %+v, %v; want %+v", got, err, target)
	}
	if _, err := currentRuntime(t.Context(), other, otherArch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("foreign legacy runtime: %v", err)
	}
}

func TestInstallBootstrapSelectsExplicitOlderRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture candidate is a POSIX script")
	}
	dir := t.TempDir()
	o := rootOptions{configPath: filepath.Join(dir, "pih", "config.sqlite")}
	old := filepath.Join(dir, "old")
	newer := filepath.Join(dir, "new")
	archive := filepath.Join(dir, "bundle")
	const binary = "#!/bin/sh\ntest \"$1\" = selftest\n"
	writePiLaunchFixture(t, old, binary, 0o700)
	writePiLaunchFixture(t, newer, binary+"# newer\n", 0o700)
	writeInstallerBundle(t, archive)
	store, err := o.runtimeStore()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Install(t.Context(), newer, "1.2.4", verifyRuntimeConfig(o.configPath)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"install-bootstrap", old, "1.2.3", archive, "--config", o.configPath}
	if code := Execute(t.Context(), args, nil, &out, &out); code != 0 {
		t.Fatalf("install bootstrap exit %d: %s", code, &out)
	}
	target, err := store.Current(t.Context())
	if err != nil || target.Version != "v1.2.3" {
		t.Fatalf("selected runtime = %+v, %v", target, err)
	}
}

func writeInstallerBundle(t *testing.T, name string) {
	t.Helper()
	var content bytes.Buffer
	gz := gzip.NewWriter(&content)
	tarball := tar.NewWriter(gz)
	for _, path := range [...]string{"pi-launcher/src/main.ts", "pih-control/src/egress-preload.ts", "pih-host/src/main.ts",
		"pih-bridge/package.json", "pih-bridge/src/identity.ts", "pih-bridge/src/index.ts"} {
		if err := tarball.WriteHeader(&tar.Header{Name: "node/" + path, Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tarball.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, content.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestInstalledBridgeUsesSelectedRelease(t *testing.T) {
	root := t.TempDir()
	stable := filepath.Join(root, "bin", "pih")
	bridge := filepath.Join(root, "bin", ".pih-runtime", "pih-bridge")
	index := filepath.Join(bridge, "src", "index.ts")
	t.Setenv("PIH_STABLE_ENTRY", stable)
	writePiLaunchFixture(t, filepath.Join(bridge, "package.json"), "{}", 0o600)
	writePiLaunchFixture(t, index, "old bridge", 0o600)
	target := self.Runtime{Path: filepath.Join(root, "versions", "v1.2.3", "pih")}
	if err := refreshInstalledBridge(target); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "export { default }") || !strings.Contains(string(data), "v1.2.3") {
		t.Fatalf("stable bridge entry = %q", data)
	}
}

func TestInstallBootstrapRepairsCorruptBootRecord(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture candidate is a POSIX script")
	}
	dir := t.TempDir()
	o := rootOptions{configPath: filepath.Join(dir, "config.sqlite")}
	store, err := o.runtimeStore()
	if err != nil {
		t.Fatal(err)
	}
	boot := filepath.Join(store.Root, self.BootFile)
	writePiLaunchFixture(t, boot, "SQLite format", 0o600)
	binary, archive := filepath.Join(dir, "candidate"), filepath.Join(dir, "bundle")
	writePiLaunchFixture(t, binary, "#!/bin/sh\ntest \"$1\" = selftest\n", 0o700)
	writeInstallerBundle(t, archive)
	if err := o.installBootstrap(t.Context(), binary, "1.2.3", archive); err != nil {
		t.Fatal(err)
	}
	target, err := store.Current(t.Context())
	if err != nil || target.Version != "v1.2.3" {
		t.Fatalf("repaired runtime = %+v, %v", target, err)
	}
}
