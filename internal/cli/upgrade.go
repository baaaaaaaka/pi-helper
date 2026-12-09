package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/app"
	"golang.org/x/mod/semver"

	"github.com/spf13/cobra"
)

const (
	piModule        = "@earendil-works/pi-coding-agent"
	maxVersionBytes = 130
)

func (o *rootOptions) runPiUpgrade(cmd *cobra.Command, args []string) (err error) {
	want := ""
	if len(args) == 1 {
		want = strings.TrimPrefix(args[0], "v")
	}
	if want != "" && !validPiVersion(want) {
		return fmt.Errorf("invalid Pi version %q", want)
	}
	cfg, err := o.readConfig()
	if err != nil {
		return err
	}
	r, err := o.runtime()
	if err != nil {
		return err
	}
	r.progress = cmd.ErrOrStderr()
	defer r.transport.CloseIdleConnections()
	stop, err := r.chooseProxy(cmd, cfg, "")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stop()) }()
	if o.upgradePiPath != "" {
		return r.upgradeExternalPi(cmd, o.upgradePiPath, want)
	}
	next, err := r.upgradeManagedPi(cmd.Context(), want)
	if err != nil {
		return err
	}
	return writeLine(cmd, "Pi upgraded: %s", next)
}

type managedPiUpgrade struct{ runtime *cliRuntime }

func (u managedPiUpgrade) Upgrade(ctx context.Context) error {
	_, err := u.runtime.upgradeManagedPi(ctx, "")
	return err
}

func (r *cliRuntime) upgradeManagedPi(ctx context.Context, want string) (string, error) {
	if err := configureManagedPiUpdate(r.agentDir); err != nil {
		return "", fmt.Errorf("configure Pi self-update: %w", err)
	}
	dir, err := localRuntimeDir()
	if err != nil {
		return "", err
	}
	manager := r.piManager()
	manager.Gate = app.PiUpgradeGate{RuntimeDir: dir}
	return manager.Upgrade(ctx, want)
}

func validPiVersion(s string) bool {
	return len(s) < maxVersionBytes && semver.Canonical("v"+s) == "v"+s
}

func (r *cliRuntime) upgradeExternalPi(cmd *cobra.Command, target, version string) error {
	prefix, err := externalPiPrefix(target, runtime.GOOS)
	if err != nil {
		return err
	}
	spec := piModule
	if version != "" {
		spec += "@" + version
	}
	return r.run(cmd, []string{"npm", "install", "--global", "--prefix", prefix, "--ignore-scripts", "--no-audit", "--no-fund", spec})
}

func externalPiPrefix(target, goos string) (string, error) {
	if !filepath.IsAbs(target) {
		return "", errors.New("--upgrade-pi-path must be an absolute executable path")
	}
	path, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	entry := filepath.FromSlash("/node_modules/" + piModule + "/dist/bundle/cli.js")
	if goos == "windows" {
		return windowsPiPrefix(path, entry)
	}
	prefix, ok := strings.CutSuffix(path, filepath.FromSlash("/lib")+entry)
	if !ok || prefix == "" {
		return "", errors.New("--upgrade-pi-path requires Pi in a global npm prefix")
	}
	return prefix, nil
}

func windowsPiPrefix(path, suffix string) (string, error) {
	base := strings.ToLower(filepath.Base(path))
	if base == "pi.cmd" || base == "pi.ps1" || base == "pi" {
		dir := filepath.Dir(path)
		path = filepath.Join(dir, suffix)
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if info.Mode().IsRegular() {
			return dir, nil
		}
	} else if cut := len(path) - len(suffix); cut > 0 && strings.EqualFold(path[cut:], suffix) {
		return filepath.Clean(path[:cut] + string(filepath.Separator)), nil
	}
	return "", errors.New("--upgrade-pi-path requires Pi in a global npm prefix")
}

func (r *cliRuntime) doctorManagedPi(cmd *cobra.Command) error {
	root := r.piManager().Root
	f, err := os.Open(filepath.Join(root, "current"))
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("managed Pi is unavailable; run `pih setup`")
	}
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxVersionBytes))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	current := strings.TrimSuffix(string(data), "\n")
	if !validPiVersion(current) {
		return errors.New("managed Pi version is invalid; run `pih --upgrade-pi`")
	}
	entry := filepath.Join(root, "versions", current, "node_modules", filepath.FromSlash(piModule), "dist", "bundle", "cli.js")
	info, err := os.Stat(entry)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Pi entry %q is not a regular file", entry)
	}
	return writeLine(cmd, "Pi: %s (%s)", current, entry)
}
