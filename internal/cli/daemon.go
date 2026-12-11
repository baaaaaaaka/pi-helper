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
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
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
	dir, err := localRuntimeDir()
	if err != nil {
		return err
	}
	_, err = attach.RunTTY(cmd.Context(), func(ctx context.Context, size attach.Size) (attach.Link, error) {
		return app.OpenTerminal(ctx, dir, args[0], size)
	})
	return err
}

func (o *rootOptions) runTeams(cmd *cobra.Command, _ []string) error {
	interval, err := cmd.Flags().GetDuration("interval")
	if err != nil {
		return err
	}
	if cmd.Flags().Changed("interval") && interval <= 0 {
		return errors.New("--interval must be positive")
	}
	cfg, err := o.daemonConfig(cmd)
	if err != nil {
		return err
	}
	cfg.Teams, err = resolveDaemonTeams(cfg)
	if err != nil {
		return err
	}
	if cfg.Teams == nil {
		return errors.New("Teams is not configured")
	}
	desc, err := teamsStopDescription(cfg.Teams.Anchor)
	if err != nil {
		return err
	}
	if desc != "" {
		return errors.New(desc)
	}
	if cmd.Flags().Changed("interval") {
		cfg.Teams.Interval = interval
	}
	cfg.Teams.Registry, err = cmd.Flags().GetBool("machine-registry")
	if err != nil {
		return err
	}
	cfg.TeamsStart = app.TeamsForeground
	once, err := cmd.Flags().GetBool("once")
	if err != nil {
		return err
	}
	if once {
		cfg.Teams.Mode = app.TeamsOnce
		if err := launchDaemon(cmd, cfg); err != nil || cmd.Context().Err() != nil {
			return err
		}
		return writeLine(cmd, "Teams poll cycle complete (--once); exiting")
	}
	return launchDaemon(cmd, cfg)
}

func (o *rootOptions) runDaemon(cmd *cobra.Command, _ []string) error {
	cfg, err := o.daemonConfig(cmd)
	if err != nil {
		return err
	}
	cfg.Teams, err = resolveDaemonTeams(cfg)
	if err != nil {
		if _, writeErr := fmt.Fprintf(cmd.ErrOrStderr(), "Teams configuration failed: %v. Run pih teams doctor.\\n", err); writeErr != nil {
			return errors.Join(err, writeErr)
		}
	}
	return launchDaemon(cmd, cfg)
}

func launchDaemon(cmd *cobra.Command, cfg app.Config) error {
	err := app.Run(cmd.Context(), cfg)
	if errors.Is(err, engine.ErrRestart) {
		return daemonRestartError{err}
	}
	return err
}

func resolveDaemonTeams(cfg app.Config) (*app.TeamsConfig, error) {
	label := os.Getenv("PIH_TEAMS_MACHINE_LABEL")
	if label == "" {
		label = cfg.Host
	}
	return app.ResolveTeams(cfg.StateDir, label)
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
	cfg.Host, cfg.Seam, cfg.Now = host, seam, time.Now
	cfg.TeamsPathConfig = app.TeamsPathConfig(r.configPath)
	cfg.TeamsASRCommand = os.Getenv("PIH_TEAMS_ASR_COMMAND")
	cfg.Version, cfg.Log = buildVersion(), cmd.ErrOrStderr()
	cfg.Updater = o.daemonUpdater(r, cfg.Version, cfg.Now)
	if os.Getenv("PIH_PI_ENTRY") == "" {
		cfg.PiUpgrader = managedPiUpgrade{r}
	}
	cfg.OpenPi = func(ctx context.Context) (app.PiRuntime, error) {
		launch := *r
		closePi, err := launch.openPi(ctx)
		return app.PiRuntime{Node: launch.node, Entry: launch.entry, Close: closePi}, err
	}
	cfg.StartNetwork = func(ctx context.Context) (app.Network, error) {
		r.progress = cfg.Log
		network, err := o.daemonNetwork(ctx, r, cfg.HostEntry)
		if err == nil {
			network.Close = r.startProviderSubscriptions(ctx, cfg.Now, cfg.Log, network.Close)
		}
		return network, err
	}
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
	if root := bundledNodeRoot(); root != "" {
		return filepath.Join(root, "pih-host", "src", "main.ts"), nil
	}
	if path := os.Getenv("PIH_HOST_ENTRY"); path != "" {
		return filepath.Abs(path)
	}
	if os.Getenv("PIH_EGRESS_DIR") != "" {
		path, err := piRuntimeScript("pih-host")
		if err != nil {
			return "", err
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, nil
		}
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

func (o *rootOptions) daemonNetwork(ctx context.Context, r *cliRuntime, hostEntry string) (app.Network, error) {
	cfg, err := o.readConfig()
	if err != nil {
		return app.Network{}, err
	}
	profile, err := routeProfile(cfg, "")
	if err != nil {
		return app.Network{}, err
	}
	addr, stop, err := r.startDaemonRoute(ctx, cfg, profile)
	if err != nil {
		return app.Network{}, err
	}
	closeNetwork := func() error {
		r.transport.CloseIdleConnections()
		return stop()
	}
	if err := r.setProxy(addr); err != nil {
		return app.Network{}, errors.Join(err, closeNetwork())
	}
	assetsClient := &http.Client{Transport: r.transport}
	graphClient := assetsClient
	if profile.ID != "" {
		graphTransport, err := newGraphProxyTransport(addr)
		if err != nil {
			return app.Network{}, errors.Join(err, closeNetwork())
		}
		// close is nil on the initial lease: closeNetwork stops the shared initial route,
		// while recovery closes any replacement stack it starts.
		recovery := newGraphRecovery(ctx, graphLease{transport: graphTransport, proxyURL: addr},
			func(startCtx context.Context) (graphLease, error) { return startGraphProxyLease(startCtx, profile) },
			probeGraphRoute, time.Now, graphFailureWindow, r.progress)
		prevClose := closeNetwork
		closeNetwork = func() error { return errors.Join(recovery.close(), prevClose()) }
		graphClient = &http.Client{Transport: recovery}
	}
	return app.Network{HTTP: graphClient, Assets: assets.New(filepath.Join(filepath.Dir(r.configPath), "assets"), assetsClient),
		Env: append(proxyEnv(addr), "PIH_CONFIG="+r.configPath), Close: closeNetwork,
		HostEnv: r.daemonHostEnvironment(hostEntry, profile, addr)}, nil
}

func (r *cliRuntime) startDaemonRoute(ctx context.Context, cfg config.Config, profile config.Profile) (string, func() error, error) {
	if profile.ID == "" {
		return r.connectProxy()
	}
	stop, err := r.routeProfile(ctx, profile, cfg.Instances)
	if err != nil {
		return "", nil, err
	}
	return r.proxyURL, stop, nil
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

func localRuntimeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return app.RuntimeDir(home)
}
