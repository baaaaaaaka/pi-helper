package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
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
	return self.Store{Root: filepath.Join(filepath.Dir(path), "runtime"), GOOS: runtime.GOOS}, err
}

func resolveServiceRuntime(ctx context.Context, spec service.Spec) (string, error) {
	o := rootOptions{configPath: spec.Environment["PIH_CONFIG"]}
	store, err := o.runtimeStore()
	if err != nil {
		return "", err
	}
	target, err := store.Current(ctx)
	if errors.Is(err, os.ErrNotExist) {
		return spec.Executable, nil
	}
	return target.Path, err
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
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	return true, exitCodeFor(child.Run())
}

func activeExecutable(ctx context.Context, args []string) (string, error) {
	// The readiness probe must check the candidate itself.
	if skipRuntimeHandoff(args) {
		return "", nil
	}
	store, err := (&rootOptions{}).runtimeStore()
	if err != nil {
		return "", err
	}
	target, err := store.Current(ctx)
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

func skipRuntimeHandoff(args []string) bool {
	return len(args) > 0 && args[0] == "selftest" ||
		len(args) >= 3 && args[0] == "teams" && args[1] == "service" && args[2] == "supervise"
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
		releases, err := source.List(ctx)
		if err != nil {
			return err
		}
		candidate, err := opts.selectRelease(releases, buildVersion(), time.Now())
		if err != nil {
			return err
		}
		if candidate == nil {
			return writeLine(cmd, "Already up to date.")
		}
		return o.installRelease(ctx, cmd, source, *candidate)
	})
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

func (o *rootOptions) installRelease(ctx context.Context, cmd *cobra.Command, source self.ReleaseSource, release self.AutoUpdateCandidate) (err error) {
	store, err := o.runtimeStore()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(store.Root, 0700); err != nil {
		return err
	}
	binary, err := source.Download(ctx, release, store.Root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(binary.Path)) }()
	path, err := o.path()
	if err != nil {
		return err
	}
	target, err := store.Install(ctx, binary.Path, release.Version, func(ctx context.Context, runtime self.Runtime) error {
		check := exec.CommandContext(ctx, runtime.Path, "selftest", "--config", path)
		var output limitedBuffer
		check.Stdout, check.Stderr = &output, &output
		if err := check.Run(); err != nil {
			return fmt.Errorf("pih readiness check: %w: %s", err, output.String())
		}
		return nil
	})
	if err != nil {
		return err
	}
	return writeLine(cmd, "Updated to %s.", target.Version)
}
