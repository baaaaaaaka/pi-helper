package installtest

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstallShRejectsUnknownArg(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX installer")
	}
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	scriptPath := filepath.Join(repoRoot, "install.sh")
	cmd := exec.Command("sh", scriptPath, "--unknown")
	cmd.Dir = repoRoot
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected unknown arg error")
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected ExitError, got %T", err)
	}
	if exitErr.ExitCode() != 2 {
		t.Fatalf("expected exit code 2, got %d\n%s", exitErr.ExitCode(), string(output))
	}
}

const fixtureBinary = "#!/bin/sh\nprintf 'fixture pih %s\\n' \"$*\"\n"

type installRun struct {
	root, home, bin, files, asset string
}

func newInstallRun(t *testing.T) installRun {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX installer")
	}
	r := installRun{root: t.TempDir(), asset: "pih_1.2.3_" + runtime.GOOS + "_" + runtime.GOARCH}
	r.home, r.bin, r.files = filepath.Join(r.root, "home dir"), filepath.Join(r.root, "install dir"), filepath.Join(r.root, "files")
	for _, dir := range []string{r.home, r.bin, r.files, filepath.Join(r.root, "tools")} {
		must(t, os.MkdirAll(dir, 0o700))
	}
	write(t, filepath.Join(r.files, r.asset), fixtureBinary)
	write(t, filepath.Join(r.files, "pih_runtime_1.2.3.tar.gz"), "runtime data")
	write(t, filepath.Join(r.files, "checksums.txt"), fmt.Sprintf("%x  %s\n%x  %s\n",
		sha256.Sum256([]byte(fixtureBinary)), r.asset,
		sha256.Sum256([]byte("runtime data")), "pih_runtime_1.2.3.tar.gz"))
	write(t, filepath.Join(r.root, "tools", "curl"), fakeCurl)
	write(t, filepath.Join(r.root, "tools", "tar"), fakeTar)
	return r
}

const fakeCurl = `#!/bin/sh
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) output=$2; shift ;;
    http://*) url=$1 ;;
  esac
  shift
done
case "$url" in
  */repos/owner/name/releases/latest)
    printf 'api\n' >> "$REQUESTS"
    if [ -n "${NO_FINAL:-}" ]; then exit 22; fi
    printf '{"tag_name":"v1.2.3"}\n' > "$output"
    ;;
  */owner/name/releases/latest)
    printf 'redirect\n' >> "$REQUESTS"
    printf '%s\n' "${LATEST_URL:-http://files/owner/name/releases/tag/v1.2.3}"
    ;;
  *) cp "$FILES/${url##*/}" "$output" ;;
esac
`

const fakeTar = `#!/bin/sh
dir=$4
mkdir -p "$dir/node/pi-launcher/src" "$dir/node/pih-bridge/src" \
  "$dir/node/pih-control/src" "$dir/node/pih-host/src"
touch "$dir/node/pi-launcher/src/main.ts" "$dir/node/pih-bridge/package.json" \
  "$dir/node/pih-bridge/src/index.ts" "$dir/node/pih-bridge/src/identity.ts" \
  "$dir/node/pih-control/src/egress-preload.ts" \
  "$dir/node/pih-host/src/main.ts"
`

func (r installRun) command(shell string, overrides ...string) *exec.Cmd {
	cmd := exec.Command("sh", "../../install.sh", "--repo", "owner/name")
	cmd.Env = append([]string{
		"PATH=" + filepath.Join(r.root, "tools") + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + r.home, "SHELL=" + shell, "FILES=" + r.files, "REQUESTS=" + filepath.Join(r.root, "requests"),
		"PIH_INSTALL_DIR=" + r.bin, "PIH_RELEASE_BASE=http://files", "PIH_API_BASE=http://files",
	}, overrides...)
	return cmd
}

func (r installRun) install(t *testing.T, shell string, overrides ...string) {
	t.Helper()
	output, err := r.command(shell, overrides...).CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "Installed "+filepath.Join(r.physicalBin(t), "pih")) {
		t.Fatalf("missing installed path: %s", output)
	}
}

func (r installRun) physicalBin(t *testing.T) string {
	t.Helper()
	bin, err := filepath.EvalSymlinks(r.bin)
	must(t, err)
	return bin
}

func TestInstallShLatestUsesRedirectBeforeAPI(t *testing.T) {
	r := newInstallRun(t)
	r.install(t, "")
	if got := read(t, filepath.Join(r.root, "requests")); got != "redirect\n" {
		t.Fatalf("requests = %q", got)
	}
}

func TestInstallShLatestFallsBackToAPIWhenRedirectUnavailable(t *testing.T) {
	r := newInstallRun(t)
	r.install(t, "", "LATEST_URL=http://files/owner/name/releases/latest")
	if got := read(t, filepath.Join(r.root, "requests")); got != "redirect\napi\n" {
		t.Fatalf("requests = %q", got)
	}
}

// With only prereleases published, GitHub redirects /releases/latest to /releases.
func TestInstallShLatestWithoutFinalReleaseExplainsHowToPickAVersion(t *testing.T) {
	r := newInstallRun(t)
	output, err := r.command("", "LATEST_URL=http://files/owner/name/releases", "NO_FINAL=1").CombinedOutput()
	if err == nil || !strings.Contains(string(output), "Pass --version vX.Y.Z, or a prerelease") {
		t.Fatalf("expected guidance: %v\n%s", err, output)
	}
}

func TestInstallShChecksumMismatch(t *testing.T) {
	r := newInstallRun(t)
	target := filepath.Join(r.bin, "pih")
	write(t, target, "previous release")
	write(t, filepath.Join(r.files, "checksums.txt"), strings.Repeat("0", 64)+"  "+r.asset+"\n")
	output, err := r.command("").CombinedOutput()
	if err == nil || !strings.Contains(string(output), "Checksum verification failed") {
		t.Fatalf("expected checksum error: %v\n%s", err, output)
	}
	if got := read(t, target); got != "previous release" {
		t.Fatalf("existing binary changed: %q", got)
	}
}

func TestInstallShPathSnippetActivatesWhenHomeContainsSpaces(t *testing.T) {
	r := newInstallRun(t)
	rc := filepath.Join(r.home, ".bashrc")
	write(t, rc, "printf 'profile sourced\\n'\n")
	r.install(t, "/bin/bash")
	r.install(t, "/bin/bash")
	profile := read(t, rc)
	if strings.Count(profile, "path.sh") != 2 {
		t.Fatalf("expected one source line: %q", profile)
	}
	cmd := exec.Command("sh", "-c", `. "$HOME/.profile"; command -v pih; command -v pi`)
	cmd.Env = []string{"HOME=" + r.home, "PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	bin := r.physicalBin(t)
	want := filepath.Join(bin, "pih") + "\n" + filepath.Join(bin, "pi") + "\n"
	if err != nil || string(out) != want {
		t.Fatalf("activate PATH: %v\n%s", err, out)
	}
}

func TestInstallShPreservesExistingPi(t *testing.T) {
	r := newInstallRun(t)
	external := filepath.Join(r.bin, "pi")
	write(t, external, "external Pi")
	output, err := r.command("").CombinedOutput()
	if err == nil || !strings.Contains(string(output), "already exists") {
		t.Fatalf("expected existing Pi conflict: %v\n%s", err, output)
	}
	if got := read(t, external); got != "external Pi" {
		t.Fatalf("external Pi changed: %q", got)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return string(b)
}

func write(t *testing.T, path, data string) {
	t.Helper()
	must(t, os.WriteFile(path, []byte(data), 0o700))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstallShRejectsSymlinkLoopWithoutChangingLinks(t *testing.T) {
	r := newInstallRun(t)
	links := map[string]string{"pih": "next", "next": "pih"}
	for link, target := range links {
		must(t, os.Symlink(target, filepath.Join(r.bin, link)))
	}
	output, err := r.command("").CombinedOutput()
	if err == nil || !strings.Contains(string(output), "symlink loop") {
		t.Fatalf("expected symlink loop error: %v\n%s", err, output)
	}
	for link, target := range links {
		got, err := os.Readlink(filepath.Join(r.bin, link))
		must(t, err)
		if got != target {
			t.Fatalf("link %s = %q, want %q", link, got, target)
		}
	}
}

func TestInstallShPreservesDirectoryAndMultiHopFileSymlinks(t *testing.T) {
	r := newInstallRun(t)
	real := r.bin
	r.bin = filepath.Join(r.root, "linked bin")
	must(t, os.Symlink(real, r.bin))
	must(t, os.Symlink("current pih", filepath.Join(real, "pih")))
	must(t, os.Symlink("release/physical", filepath.Join(real, "current pih")))
	r.install(t, "")
	for path, want := range map[string]string{r.bin: real, filepath.Join(real, "pih"): "current pih",
		filepath.Join(real, "current pih"): "release/physical"} {
		got, err := os.Readlink(path)
		must(t, err)
		if got != want {
			t.Fatalf("link %s = %q, want %q", path, got, want)
		}
	}
	if got := read(t, filepath.Join(real, "release", "physical")); got != fixtureBinary {
		t.Fatalf("physical target = %q", got)
	}
}

func TestInstallShDoesNotSourceUserShellConfigsDuringInstall(t *testing.T) {
	r := newInstallRun(t)
	for _, name := range []string{".bash_profile", ".bashrc"} {
		write(t, filepath.Join(r.home, name), "touch \"$HOME/profile-sourced\"\n")
	}
	r.install(t, "/bin/bash", "PATH="+filepath.Join(r.root, "tools")+":"+r.bin+":"+os.Getenv("PATH"))
	_, err := os.Stat(filepath.Join(r.home, "profile-sourced"))
	if !os.IsNotExist(err) {
		t.Fatalf("profile marker exists or cannot be checked: %v", err)
	}
	for _, name := range []string{".bash_profile", ".bashrc"} {
		if got := read(t, filepath.Join(r.home, name)); !strings.Contains(got, "path.sh") {
			t.Fatalf("%s did not receive PATH activation: %q", name, got)
		}
	}
}

func TestInstallShPublishesCompatibilityCommand(t *testing.T) {
	r := newInstallRun(t)
	r.install(t, "/bin/bash")
	out, err := exec.Command(filepath.Join(r.physicalBin(t), "pi-helper"), "--version").CombinedOutput()
	if err != nil || string(out) != "fixture pih --version\n" {
		t.Fatalf("pi-helper --version: %v\n%s", err, out)
	}
}

func TestInstallShRepeatedSnippetPreservesPath(t *testing.T) {
	r := newInstallRun(t)
	r.install(t, "/bin/bash")
	cmd := exec.Command("sh", "-c", `PATH=/usr/bin; . "$HOME/.profile"; PATH="/other:$PATH"; . "$HOME/.profile"; printf '%s' "$PATH"`)
	cmd.Env = []string{"HOME=" + r.home}
	out, err := cmd.CombinedOutput()
	want := r.physicalBin(t) + ":/other:/usr/bin"
	if err != nil || string(out) != want {
		t.Fatalf("PATH = %q, %v; want %q", out, err, want)
	}
}

func TestInstallShSelectsLinuxArm64(t *testing.T) {
	r := newInstallRun(t)
	write(t, filepath.Join(r.root, "tools", "uname"), "#!/bin/sh\ncase $1 in -s) echo Linux;; -m) echo aarch64;; esac\n")
	const arm = "pih_1.2.3_linux_arm64"
	write(t, filepath.Join(r.files, arm), fixtureBinary)
	checksums := filepath.Join(r.files, "checksums.txt")
	if r.asset != arm {
		write(t, checksums, read(t, checksums)+fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(fixtureBinary)), arm))
	}
	r.install(t, "/bin/bash")
}

func TestInstallShRepairsMissingRuntimeEntry(t *testing.T) {
	r := newInstallRun(t)
	r.install(t, "/bin/bash")
	root := filepath.Join(r.bin, ".pih-runtime")
	hash := strings.TrimSpace(read(t, filepath.Join(root, "current")))
	entry := filepath.Join(root, hash, "node", "pih-host", "src", "main.ts")
	must(t, os.Remove(entry))
	r.install(t, "/bin/bash")
	_, err := os.Stat(entry)
	must(t, err)
}
