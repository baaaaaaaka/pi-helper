package installtest

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallPowerShellRepairsMissingRuntimeEntry(t *testing.T) {
	root := t.TempDir()
	fixture := filepath.Join(root, "runtime.tar.gz")
	makeWindowsRuntimeArchive(t, fixture)
	archive := read(t, fixture)
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(archive)))
	bin := filepath.Join(root, "bin")
	target := filepath.Join(bin, ".pih-runtime", hash, "node")
	bridge := filepath.Join(target, "pih-bridge", "src")
	must(t, os.MkdirAll(bridge, 0o700))
	write(t, filepath.Join(bridge, "index.ts"), "fixture")
	script := read(t, "../../install.ps1")
	start, end := strings.Index(script, "function Publish-File"), strings.Index(script, "function New-PiLauncher")
	if start < 0 || end <= start {
		t.Fatal("installer functions missing")
	}
	wrapper := filepath.Join(root, "fixture.ps1")
	write(t, wrapper, "$ErrorActionPreference = 'Stop'\nfunction tar.exe { throw 'tar.exe resolved from PATH' }\n"+script[start:end]+
		"\n$dir=$env:PIH_FIXTURE_BIN\n$tmp=$env:PIH_FIXTURE_ROOT\nPublish-Runtime $env:PIH_FIXTURE_ARCHIVE\n")
	cmd := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", wrapper)
	cmd.Env = append(os.Environ(), "PIH_FIXTURE_BIN="+bin, "PIH_FIXTURE_ROOT="+root, "PIH_FIXTURE_ARCHIVE="+fixture)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("PowerShell installer: %v\n%s", err, out)
	}
	if got := read(t, filepath.Join(target, "pih-host", "src", "main.ts")); got != "fixture" {
		t.Fatalf("repaired host entry = %q", got)
	}
}

func makeWindowsRuntimeArchive(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	must(t, err)
	gz := gzip.NewWriter(f)
	tarball := tar.NewWriter(gz)
	const payload = "fixture"
	for _, name := range [...]string{"node/pi-launcher/src/main.ts", "node/pih-control/src/egress-preload.ts", "node/pih-host/src/main.ts",
		"node/pih-bridge/package.json", "node/pih-bridge/src/identity.ts", "node/pih-bridge/src/index.ts"} {
		must(t, tarball.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(payload))}))
		_, err := tarball.Write([]byte(payload))
		must(t, err)
	}
	must(t, tarball.Close())
	must(t, gz.Close())
	must(t, f.Close())
}
