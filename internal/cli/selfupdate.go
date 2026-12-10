package cli

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/service"
	"github.com/baaaaaaaka/pi-helper/internal/update/self"
	"github.com/spf13/cobra"
)

const (
	defaultReleaseRepo = "baaaaaaaka/pi-helper"
	updateLimit        = 120 * time.Second
)

func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if v, valid := self.NormalizeVersion(info.Main.Version); valid {
			return v
		}
	}
	return "dev"
}

func (o *rootOptions) runtimeStore() (self.Store, error) {
	path, err := o.path()
	return platformRuntimeStore(path, runtime.GOOS, runtime.GOARCH), err
}

func platformRuntimeStore(configPath, goos, goarch string) self.Store {
	return self.Store{Root: filepath.Join(filepath.Dir(configPath), "runtime", goos+"-"+goarch), GOOS: goos}
}

func currentRuntime(ctx context.Context, store self.Store, goarch string) (self.Runtime, error) {
	target, err := store.Current(ctx)
	if !errors.Is(err, os.ErrNotExist) {
		return target, err
	}
	legacy := self.Store{Root: filepath.Dir(store.Root), GOOS: store.GOOS}
	target, err = legacy.Current(ctx)
	if err != nil {
		return self.Runtime{}, err
	}
	info, err := buildinfo.ReadFile(target.Path)
	if err != nil {
		return self.Runtime{}, fmt.Errorf("inspect legacy pih runtime: %w", err)
	}
	settings := make(map[string]string, len(info.Settings))
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if settings["GOOS"] != store.GOOS || settings["GOARCH"] != goarch {
		return self.Runtime{}, os.ErrNotExist
	}
	return target, nil
}

func resolveServiceRuntime(ctx context.Context, spec service.Spec) (string, error) {
	o := rootOptions{configPath: spec.Environment["PIH_CONFIG"]}
	store, err := o.runtimeStore()
	if err != nil {
		return "", err
	}
	target, err := currentRuntime(ctx, store, runtime.GOARCH)
	if errors.Is(err, os.ErrNotExist) {
		return spec.Executable, nil
	}
	return target.Path, err
}

func watchServiceRuntime(ctx context.Context, spec service.Spec) (string, error) {
	o := rootOptions{configPath: spec.Environment["PIH_CONFIG"]}
	store, err := o.runtimeStore()
	if err != nil {
		return "", err
	}
	// Platform-scoped installs take effect on the next service start. The
	// supervisor must not cancel an active daemon after a manual update.
	if _, err := store.Snapshot(ctx); !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return resolveServiceRuntime(ctx, spec)
}

// StartInstalled forwards the stable launcher's invocation to the active runtime.
func StartInstalled(ctx context.Context, args []string) (handled bool, code int) {
	target, err := activeExecutable(ctx, args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: runtime startup: %v\n", err)
		return true, 1
	}
	if target == "" {
		return false, 0
	}
	child := exec.CommandContext(ctx, target, args...)
	if os.Getenv("PIH_STABLE_ENTRY") == "" {
		if entry, err := os.Executable(); err == nil {
			child.Env = append(child.Environ(), "PIH_STABLE_ENTRY="+entry)
		}
	}
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	return true, exitCodeFor(child.Run())
}

func activeExecutable(ctx context.Context, args []string) (string, error) {
	opts, skip := runtimeHandoffOptions(args)
	if skip {
		return "", nil
	}
	store, err := opts.runtimeStore()
	if err != nil {
		return "", err
	}
	target, err := currentRuntime(ctx, store, runtime.GOARCH)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	current, err := os.Executable()
	if err != nil {
		return "", err
	}
	currentInfo, err := os.Stat(current)
	if err != nil {
		return "", err
	}
	targetInfo, err := os.Stat(target.Path)
	if err != nil {
		return "", err
	}
	if os.SameFile(currentInfo, targetInfo) {
		return "", nil
	}
	return target.Path, nil
}

func runtimeHandoffOptions(args []string) (rootOptions, bool) {
	opts := rootOptions{}
	if len(args) == 0 {
		return opts, false
	}
	root := opts.command()
	cmd, flags, err := root.Find(args)
	if err != nil {
		return opts, true
	}
	// Readiness and supervision must use the executable that was invoked.
	if cmd.Name() == "selftest" || cmd.Name() == "supervise" || cmd.Name() == "install-bootstrap" {
		return opts, true
	}
	if cmd.DisableFlagParsing {
		if i := slices.Index(args, cmd.Name()); i >= 0 {
			cmd, flags = root, args[:i]
		}
	}
	cmd.InitDefaultHelpFlag()
	cmd.InitDefaultVersionFlag()
	err = cmd.ParseFlags(flags)
	return opts, err != nil
}

func newSelftestCmd(o *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use: "selftest", Short: "Verify this binary can start and read its configuration", Hidden: true, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := o.readConfig(); err != nil {
				return fmt.Errorf("selftest: read config: %w", err)
			}
			return writeLine(cmd, "selftest: ok")
		},
	}
}

type upgradeOptions struct {
	repo, version string
	prerelease    bool
}

func newUpgradeCmd(o *rootOptions) *cobra.Command {
	opts := upgradeOptions{}
	cmd := &cobra.Command{Use: "upgrade", Short: "Upgrade pih from GitHub releases", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return o.upgrade(cmd, opts) }}
	cmd.Flags().StringVar(&opts.repo, "repo", defaultReleaseRepo, "Override GitHub repo (owner/name)")
	cmd.Flags().StringVar(&opts.version, "version", "", "Install a specific version (default: latest)")
	cmd.Flags().BoolVar(&opts.prerelease, "include-prerelease", false, "Allow latest to resolve to the newest GitHub prerelease")
	return cmd
}

func (o *rootOptions) upgrade(cmd *cobra.Command, opts upgradeOptions) error {
	if err := rejectTeamsChildManagement("upgrade the Teams helper", "helper update now"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), updateLimit)
	defer cancel()
	return o.withRoutedHTTP(ctx, func(client *http.Client) error {
		client.Timeout = updateLimit
		source := self.ReleaseSource{Client: client, Repo: opts.repo}
		candidate, err := opts.resolveRelease(ctx, source, buildVersion(), time.Now())
		if err != nil {
			return err
		}
		if candidate == nil {
			return writeLine(cmd, "Already up to date.")
		}
		return o.installRelease(ctx, cmd, source, *candidate)
	})
}

// resolveRelease reads the static release index first and the GitHub API only
// when the index is unreachable or lacks the requested release: unauthenticated
// API requests are limited per address, and a shared office address exhausts them.
func (o upgradeOptions) resolveRelease(ctx context.Context, source self.ReleaseSource, installed string, now time.Time) (*self.AutoUpdateCandidate, error) {
	if releases, err := source.Index(ctx, ""); err == nil {
		if candidate, err := o.selectRelease(releases, installed, now); err == nil {
			return candidate, nil
		}
	}
	releases, err := source.List(ctx)
	if err != nil {
		return nil, err
	}
	return o.selectRelease(releases, installed, now)
}

func (o upgradeOptions) selectRelease(releases []self.GitHubRelease, installed string, now time.Time) (*self.AutoUpdateCandidate, error) {
	mode := self.ManualStable
	if o.prerelease {
		mode = self.ManualPrerelease
	}
	want := strings.TrimSpace(o.version)
	if want != "" && !strings.EqualFold(want, "latest") {
		version, ok := self.NormalizeVersion(want)
		if !ok {
			return nil, fmt.Errorf("invalid pih version %q", want)
		}
		for _, release := range releases {
			id, _ := self.NormalizeVersion(release.TagName)
			if id != version {
				continue
			}
			selection := self.SelectAutoUpdateCandidate([]self.GitHubRelease{release}, self.AutoUpdateSelectionOptions{
				InstalledVersion: "0.0.0", Now: now, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Mode: self.ManualPrerelease,
			})
			if selection.Candidate != nil {
				return selection.Candidate, nil
			}
		}
		return nil, fmt.Errorf("no installable release for pih %s", want)
	}
	if _, ok := self.NormalizeVersion(installed); !ok {
		installed = "0.0.0"
	}
	return self.SelectAutoUpdateCandidate(releases, self.AutoUpdateSelectionOptions{
		InstalledVersion: installed, Now: now, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Mode: mode,
	}).Candidate, nil
}

func (o *rootOptions) installRelease(ctx context.Context, cmd *cobra.Command, source self.ReleaseSource, release self.AutoUpdateCandidate) error {
	target, err := o.prepareRelease(ctx, source, release, self.Store.Install)
	if err != nil {
		return err
	}
	return writeLine(cmd, "Updated to %s.", target.Version)
}

type runtimeInstall func(self.Store, context.Context, string, string, self.Verify) (self.Runtime, error)

func (o *rootOptions) prepareRelease(ctx context.Context, source self.ReleaseSource, release self.AutoUpdateCandidate, install runtimeInstall) (target self.Runtime, err error) {
	store, err := o.runtimeStore()
	if err != nil {
		return target, err
	}
	if err := os.MkdirAll(store.Root, 0o700); err != nil {
		return target, err
	}
	binary, err := source.Download(ctx, release, store.Root)
	if err != nil {
		return target, err
	}
	defer func() { err = errors.Join(err, os.Remove(binary.Path)) }()
	bundle, err := source.DownloadBundle(ctx, release, store.Root)
	if err != nil {
		return target, err
	}
	defer func() { err = errors.Join(err, os.Remove(bundle.Path)) }()
	if err := store.InstallBundle(ctx, release.Version, bundle.Path); err != nil {
		return target, err
	}
	path, err := o.path()
	if err != nil {
		return target, err
	}
	return install(store, ctx, binary.Path, release.Version, func(ctx context.Context, candidate self.Runtime) error {
		if err := verifyRuntimeConfig(path)(ctx, candidate); err != nil {
			return err
		}
		return refreshInstalledBridge(candidate)
	})
}

func verifyRuntimeConfig(path string) self.Verify {
	return func(ctx context.Context, runtime self.Runtime) error {
		check := exec.CommandContext(ctx, runtime.Path, "selftest", "--config", path)
		output := newPiOutput()
		check.Stdout, check.Stderr = output, output
		if err := check.Run(); err != nil {
			return fmt.Errorf("pih readiness check: %w: %s", err, output.String())
		}
		return nil
	}
}
