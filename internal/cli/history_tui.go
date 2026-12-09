package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/tui"
	"github.com/spf13/cobra"
	"modernc.org/sqlite"
)

const (
	defaultHistoryRefresh                = 5 * time.Second
	historyRefreshDisabled time.Duration = -1
)

func newTuiCmd(o *rootOptions, short string) *cobra.Command {
	var refresh time.Duration
	cmd := &cobra.Command{
		Use: "tui", Short: short, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if refresh < 0 {
				return errors.New("--refresh-interval must be non-negative")
			}
			interval := refresh
			if interval == 0 {
				interval = historyRefreshDisabled // RunHistory supplies its own default for zero.
			}
			return o.runHistoryTUI(cmd, "", interval)
		},
	}
	cmd.Flags().DurationVar(&refresh, "refresh-interval", defaultHistoryRefresh, "Auto-refresh interval (0 to disable)")
	return cmd
}

func (o *rootOptions) runHistoryTUI(cmd *cobra.Command, profile string, refresh time.Duration) error {
	if profile == "" && !interactive(cmd) {
		return errors.New("History TUI requires an interactive terminal")
	}
	agent, err := agentDir()
	if err != nil {
		return err
	}
	cfg, pending, err := o.historyStartupConfig(cmd, agent, profile)
	if err != nil {
		return err
	}
	catalog, err := newHistoryCatalog(agent)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir, err := app.RuntimeDir(home)
	if err != nil {
		return err
	}
	stateDir, err := app.StateDir(home)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	opts := tui.Options{Version: buildVersion(), RefreshInterval: refresh, DefaultCwd: cwd,
		ProxyConfigured: len(cfg.Profiles) > 0,
		ProxyEnabled:    historyProxyEnabled(cfg),
		ProxyPending:    pending,
		CheckUpdate:     o.historyUpdateCheck(buildVersion()),
		LoadStatus:      historyStatusLoader(app.NewHistoryStatusReader(dir, stateDir)),
		OpenSkills:      func(ctx context.Context) error { return o.historySkills(ctx, cmd, home) },
	}
	if pending {
		opts.LoadStatus = o.historyStatusWithProxy(opts.LoadStatus)
	}
	terminal := tui.AttachOptions{
		Open: historyTerminal(dir), Fork: historyForkTerminal(dir), Output: cmd.ErrOrStderr(),
	}
	return browseHistory(cmd.Context(), opts, func(ctx context.Context, opts tui.Options) (*tui.Selection, attach.Reason, error) {
		return tui.RunHistory(ctx, catalog, opts, terminal)
	}, func(toggle tui.ProxyToggleRequested) error {
		return o.toggleHistoryProxy(cmd, toggle)
	}, func() error {
		return o.upgrade(cmd, upgradeOptions{repo: defaultReleaseRepo})
	})
}

func (o *rootOptions) historyStartupConfig(cmd *cobra.Command, agent, profile string) (config.Config, bool, error) {
	cfg, err := o.readHistoryConfig()
	if err != nil {
		if profile == "" && historyConfigBusy(err) {
			return cfg, true, nil
		}
		return cfg, false, err
	}
	if profile != "" {
		if _, found := cfg.FindProfile(profile); !found {
			return cfg, false, fmt.Errorf("unknown command %q for %q", profile, cmd.Name())
		}
	}
	if !interactive(cmd) {
		return cfg, false, errors.New("History TUI requires an interactive terminal")
	}
	if cmd.Parent() == nil {
		cfg, err = o.setupBeforeHistory(cmd, cfg, agent, profile)
	}
	return cfg, false, err
}

func (o *rootOptions) readHistoryConfig() (config.Config, error) {
	path, err := o.path()
	if err != nil {
		return config.Config{}, err
	}
	return config.LoadPathReadOnlyNow(path)
}

func historyConfigBusy(err error) bool {
	const busy, locked = 5, 6
	var dbErr *sqlite.Error
	return errors.As(err, &dbErr) && (dbErr.Code()&0xff == busy || dbErr.Code()&0xff == locked)
}

func (o *rootOptions) historyStatusWithProxy(load func(context.Context) (tui.StatusSnapshots, error)) func(context.Context) (tui.StatusSnapshots, error) {
	return func(ctx context.Context) (tui.StatusSnapshots, error) {
		snapshot, err := load(ctx)
		cfg, configErr := o.readHistoryConfig()
		switch {
		case configErr == nil:
			snapshot.Proxy = &tui.ProxyStatus{Enabled: historyProxyEnabled(cfg), Configured: len(cfg.Profiles) > 0}
		case !historyConfigBusy(configErr):
			return snapshot, errors.Join(err, configErr)
		}
		return snapshot, err
	}
}

func historyStatusLoader(reader *app.HistoryStatusReader) func(context.Context) (tui.StatusSnapshots, error) {
	return func(ctx context.Context) (tui.StatusSnapshots, error) {
		status, err := reader.Read(ctx)
		result := tui.StatusSnapshots{
			Local:            make(map[session.SessionID]tui.SessionActivity, len(status.Local)),
			Teams:            make(map[session.SessionID]tui.SessionActivity, len(status.Teams)),
			LocalUnavailable: status.LocalUnavailable,
		}
		for _, activity := range status.Local {
			result.Local[activity.Session] = tui.SessionActivity{
				Running:          activity.State == app.HistoryRunningLocal || activity.State == app.HistoryRunningTeams,
				StartedByTeams:   activity.State == app.HistoryRunningTeams,
				WaitingForAnswer: activity.State == app.HistoryWaiting,
				Unknown:          activity.State == app.HistoryUnknown,
			}
		}
		for _, id := range status.Teams {
			result.Teams[id] = tui.SessionActivity{}
		}
		return result, err
	}
}

func historyProxyEnabled(cfg config.Config) bool {
	if cfg.ProxyEnabled != nil {
		return *cfg.ProxyEnabled
	}
	return len(cfg.Profiles) > 0
}

func historyTerminal(dir string) func(context.Context, session.SessionID, string, attach.Size) (attach.Link, error) {
	return func(ctx context.Context, id session.SessionID, cwd string, size attach.Size) (attach.Link, error) {
		if id.Path == "" {
			link, err := app.OpenHistoryNew(ctx, dir, cwd, size)
			return link, historyAttachError(err)
		}
		link, err := app.OpenTerminal(ctx, dir, piagent.ThreadID(id), size)
		return link, historyAttachError(err)
	}
}

func historyForkTerminal(dir string) func(context.Context, session.SessionID, string, attach.Size) (attach.Link, error) {
	return func(ctx context.Context, id session.SessionID, _ string, size attach.Size) (attach.Link, error) {
		link, err := app.OpenHistoryFork(ctx, dir, id, size)
		return link, historyAttachError(err)
	}
}

func historyAttachError(err error) error {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return errors.Join(errors.New("pih daemon is unavailable. Run `pih daemon run` in another terminal"), err)
	}
	return err
}

func (o *rootOptions) toggleHistoryProxy(cmd *cobra.Command, toggle tui.ProxyToggleRequested) error {
	if toggle.RequireConfig {
		if err := o.initProxy(cmd, nil); err != nil {
			return err
		}
	}
	path, err := o.path()
	if err != nil {
		return err
	}
	return (&cliRuntime{configPath: path}).persistProxyPreference(toggle.Enable)
}

func browseHistory(ctx context.Context, opts tui.Options,
	run func(context.Context, tui.Options) (*tui.Selection, attach.Reason, error),
	toggleProxy func(tui.ProxyToggleRequested) error,
	update func() error,
) error {
	const maxHistoryTransitions = 100_000
	for range maxHistoryTransitions {
		if ctx.Err() != nil {
			return nil
		}
		selection, reason, err := run(ctx, opts)
		var requested tui.UpdateRequested
		if errors.As(err, &requested) {
			return update()
		}
		var toggle tui.ProxyToggleRequested
		if errors.As(err, &toggle) {
			if err := toggleProxy(toggle); err != nil {
				return err
			}
			opts.ProxyEnabled = toggle.Enable
			opts.ProxyConfigured = opts.ProxyConfigured || toggle.RequireConfig
			continue
		}
		if errors.Is(err, context.Canceled) {
			return nil
		}
		if err != nil || selection == nil {
			return err
		}
		if reason != attach.Detached && reason != attach.Replaced {
			return nil
		}
	}
	return errors.New("history action limit reached")
}
