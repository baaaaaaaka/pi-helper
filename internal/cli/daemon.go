package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
	"github.com/spf13/cobra"
)

func newDaemonCmd(o *rootOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "daemon", Short: "Manage the local Pi daemon"}
	cmd.AddCommand(&cobra.Command{Use: "run", Short: "Run the Pi daemon in the foreground", Args: cobra.NoArgs, RunE: o.runDaemon})
	return cmd
}

func newOpenCmd() *cobra.Command {
	return &cobra.Command{Use: "open <session-id>", Short: "Open a session in Pi", Args: cobra.ExactArgs(1), RunE: openSession}
}

func openSession(cmd *cobra.Command, args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir, err := app.RuntimeDir(home)
	if err != nil {
		return err
	}
	_, err = attach.RunTTY(cmd.Context(), func(ctx context.Context, size attach.Size) (attach.Link, error) {
		return app.OpenTerminal(ctx, dir, args[0], size)
	})
	return err
}

func (o *rootOptions) runDaemon(cmd *cobra.Command, _ []string) error {
	cfg, err := o.daemonConfig(cmd)
	if err != nil {
		return err
	}
	if err := app.Run(cmd.Context(), cfg); errors.Is(err, engine.ErrRestart) {
		return daemonRestartError{err}
	} else {
		return err
	}
}

type daemonRestartError struct{ error }

func (daemonRestartError) ExitCode() int { return 75 }

func (o *rootOptions) daemonConfig(cmd *cobra.Command) (app.Config, error) {
	r, err := o.runtime()
	if err != nil {
		return app.Config{}, err
	}
	host, seam, err := daemonIdentity()
	if err != nil {
		return app.Config{}, err
	}
	cfg, err := daemonPaths(r.agentDir)
	if err != nil {
		return app.Config{}, err
	}
	label := os.Getenv("PIH_TEAMS_MACHINE_LABEL")
	if label == "" {
		label = host
	}
	cfg.Teams, err = app.ResolveTeams(cfg.StateDir, label)
	if err != nil {
		if _, writeErr := fmt.Fprintln(cmd.ErrOrStderr(), "Teams configuration failed. Run pih teams doctor."); writeErr != nil {
			return cfg, errors.Join(err, writeErr)
		}
	}
	cfg.Host, cfg.Seam, cfg.Now = host, seam, time.Now
	cfg.TeamsPathConfig = app.TeamsPathConfig(r.configPath)
	cfg.Version, cfg.Log = buildVersion(), cmd.ErrOrStderr()
	cfg.OpenPi = func(ctx context.Context) (app.PiRuntime, error) {
		closePi, err := r.openPi(ctx)
		return app.PiRuntime{Node: r.node, Entry: r.entry, Close: closePi}, err
	}
	cfg.StartNetwork = func(ctx context.Context) (app.Network, error) { return o.daemonNetwork(ctx, r) }
	return cfg, nil
}

func daemonIdentity() (string, *testseam.Seam, error) {
	seam, err := testseam.Load(os.LookupEnv)
	if err != nil {
		return "", nil, err
	}
	host, err := os.Hostname()
	if seam != nil && seam.Hostname() != "" {
		host = seam.Hostname()
	}
	return host, seam, err
}

func daemonPaths(agent string) (cfg app.Config, err error) {
	cfg.AgentDir = agent
	if cfg.Home, err = os.UserHomeDir(); err != nil {
		return cfg, err
	}
	if cfg.RuntimeDir, err = app.RuntimeDir(cfg.Home); err != nil {
		return cfg, err
	}
	if cfg.StateDir, err = app.StateDir(cfg.Home); err != nil {
		return cfg, err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return cfg, err
	}
	cfg.CacheDir = filepath.Join(cache, "pih")
	cfg.HostEntry, err = daemonHostEntry()
	return cfg, err
}

func daemonHostEntry() (string, error) {
	if path := os.Getenv("PIH_HOST_ENTRY"); path != "" {
		return filepath.Abs(path)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	const entry = "node/pih-host/src/main.ts"
	for _, base := range [...]string{filepath.Dir(exe), filepath.Join(filepath.Dir(exe), "..", "share", "pih"), "."} {
		if path, err := filepath.Abs(filepath.Join(base, entry)); err == nil {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path, nil
			}
		}
	}
	return filepath.Join(filepath.Dir(exe), "..", "share", "pih", entry), nil
}

func (o *rootOptions) daemonNetwork(ctx context.Context, r *cliRuntime) (app.Network, error) {
	cfg, err := o.readConfig()
	if err != nil {
		return app.Network{}, err
	}
	stop, err := r.route(ctx, cfg, "")
	if err != nil {
		return app.Network{}, err
	}
	addr, closeConnect, err := r.connectProxy()
	if err != nil {
		return app.Network{}, errors.Join(err, stop())
	}
	closeNetwork := func() error {
		r.transport.CloseIdleConnections()
		return errors.Join(closeConnect(), stop())
	}
	if err := r.setProxy(addr); err != nil {
		return app.Network{}, errors.Join(err, closeNetwork())
	}
	client := &http.Client{Transport: r.transport}
	return app.Network{HTTP: client, Assets: assets.New(filepath.Join(filepath.Dir(r.configPath), "assets"), client),
		Env: proxyEnv(addr), Close: closeNetwork}, nil
}

func (o *rootOptions) teamsStatus(cmd *cobra.Command, _ []string) error {
	dir, cfg, err := teamsStatusPaths()
	if err != nil {
		return err
	}
	if cfg == nil {
		return writeLine(cmd, "Teams is not configured.")
	}
	desc, err := teamsStopDescription(cfg.Anchor)
	if err != nil {
		return err
	}
	if desc != "" {
		return writeLine(cmd, "%s", desc)
	}
	info, err := lease.Read(cfg.Anchor)
	if err != nil {
		return err
	}
	s, err := app.ReadSnapshot(cfg.SnapshotPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !info.Live(time.Now(), lease.ProductionStale) || s.Generation != info.HeadGen {
		local, _ := app.ReadSnapshot(app.LocalSnapshotPath(dir))
		return writeLine(cmd, "Teams: waiting for owner (local daemon: %s)", local.Mode)
	}
	return writeLine(cmd, "Teams owner: %s\nGeneration: %d\nQueued: %d\nRunning: %d", s.Host, s.Generation, s.Queued, s.Running)
}

func teamsStatusPaths() (string, *app.TeamsConfig, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil, err
	}
	dir, err := app.RuntimeDir(home)
	if err != nil {
		return "", nil, err
	}
	state, err := app.StateDir(home)
	if err != nil {
		return "", nil, err
	}
	cfg, err := app.ResolveTeams(state, "")
	return dir, cfg, err
}
