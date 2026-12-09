package installtest

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	powerShellTestTimeout = 60 * time.Second
	powerShellOutputDrain = 2 * time.Second
)

func TestInstallPowerShellRepairsMissingRuntimeEntry(t *testing.T) {
	root := t.TempDir()
	fixture := filepath.Join(root, "runtime fixture.tar.gz")
	makeWindowsRuntimeArchive(t, fixture)
	archive := read(t, fixture)
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(archive)))
	bin := filepath.Join(root, "bin [fixture]")
	runtimeDir := filepath.Join(bin, ".pih-runtime")
	target := filepath.Join(runtimeDir, hash, "node")
	bridge := filepath.Join(target, "pih-bridge", "src")
	must(t, os.MkdirAll(bridge, 0o700))
	write(t, filepath.Join(bridge, "index.ts"), "fixture")
	out, err := runPowerShellRuntime(t, root, bin, fixture)
	if err != nil {
		t.Fatalf("PowerShell installer: %v\n%s", err, out)
	}
	t.Log(out)
	for _, stage := range [...]string{
		"Hashing the runtime archive.",
		"Checking installed runtime entries.",
		"Extracting the runtime archive with Windows tar.",
		"Checking the extracted runtime entries.",
		"Repairing installed runtime entries.",
		"Publishing the runtime bridge and version pointer.",
		"Runtime publication completed.",
	} {
		_, rest, ok := strings.Cut(out, stage)
		if !ok {
			t.Fatalf("missing PowerShell stage %q in %s", stage, out)
		}
		out = rest
	}
	if got := read(t, filepath.Join(target, "pih-host", "src", "main.ts")); got != "fixture" {
		t.Fatalf("repaired host entry = %q", got)
	}
	if got := read(t, filepath.Join(runtimeDir, "current")); got != hash+"\n" {
		t.Fatalf("current runtime = %q, want %q", got, hash)
	}
}

func TestInstallPowerShellRejectsInvalidRuntimeArchive(t *testing.T) {
	root := t.TempDir()
	fixture := filepath.Join(root, "invalid runtime.tar.gz")
	write(t, fixture, "not an archive")
	bin := filepath.Join(root, "bin")
	must(t, os.MkdirAll(bin, 0o700))
	out, err := runPowerShellRuntime(t, root, bin, fixture)
	if err == nil || !strings.Contains(out, "Could not extract the release runtime (tar exit code ") {
		t.Fatalf("PowerShell accepted an invalid runtime: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(bin, ".pih-runtime", "current")); !os.IsNotExist(err) {
		t.Fatalf("checking runtime pointer after extraction failure: %v", err)
	}
}

func runPowerShellRuntime(t *testing.T, root, bin, fixture string) (string, error) {
	t.Helper()
	script := read(t, "../../install.ps1")
	start, end := strings.Index(script, "function Publish-File"), strings.Index(script, "function New-PiLauncher")
	if start < 0 || end <= start {
		t.Fatal("installer functions missing")
	}
	wrapper := filepath.Join(root, "fixture.ps1")
	const before = `
$ErrorActionPreference = 'Stop'
$VerbosePreference = 'Continue'
function tar.exe { throw 'tar.exe resolved from PATH' }
`
	const after = `
$dir=$env:PIH_FIXTURE_BIN
$tmp=$env:PIH_FIXTURE_ROOT
$tar = Join-Path ([Environment]::SystemDirectory) 'tar.exe'
$tarVersion = [Diagnostics.FileVersionInfo]::GetVersionInfo($tar).FileVersion
Write-Output "PowerShell $($PSVersionTable.PSVersion) (policy $(Get-ExecutionPolicy)), system tar file version $tarVersion"
Write-Output 'Repairing the runtime fixture'
Publish-Runtime $env:PIH_FIXTURE_ARCHIVE
`
	write(t, wrapper, before+script[start:end]+after)
	ctx, cancel := context.WithTimeout(t.Context(), powerShellTestTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", wrapper)
	cmd.WaitDelay = powerShellOutputDrain
	// The provider can return a different spelling for an ancestor of this path.
	cmd.Env = append(os.Environ(), "PIH_FIXTURE_BIN="+bin+`\..\`+filepath.Base(bin), "PIH_FIXTURE_ROOT="+root, "PIH_FIXTURE_ARCHIVE="+fixture)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("PowerShell installer timed out after %v: %v\n%s", powerShellTestTimeout, err, out)
	}
	return string(out), err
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
