package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/spf13/cobra"
)

func newSetupCmd(o *rootOptions) *cobra.Command {
	return &cobra.Command{Use: "setup", Short: "Configure Pi for first use", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return o.firstRun(cmd, "") }}
}

func (o *rootOptions) firstRun(cmd *cobra.Command, profile string) (err error) {
	if !interactive(cmd) {
		return errors.New("Pi setup requires an interactive terminal; run `pih setup` from a terminal")
	}
	r, err := o.runtime()
	if err != nil {
		return err
	}
	r.progress = cmd.ErrOrStderr()
	var closeRoute, closePi func() error
	defer func() {
		if closePi != nil {
			err = errors.Join(err, closePi())
		}
		if closeRoute != nil {
			err = errors.Join(err, closeRoute())
		}
		r.transport.CloseIdleConnections()
	}()
	flow := r.setupFlow(cmd)
	flow.SelectProxy = func(context.Context) error {
		cfg, err := o.readConfig()
		if err != nil {
			return err
		}
		oldProxy, oldTransport := r.proxyURL, r.transport.Proxy
		closeRoute, err = r.chooseSetupProxy(cmd, cfg, profile)
		if err != nil {
			r.proxyURL, r.transport.Proxy = oldProxy, oldTransport
		}
		return err
	}
	flow.PreparePi = func(ctx context.Context) error {
		var err error
		closePi, err = r.openPi(ctx)
		return err
	}
	return flow.Run(cmd.Context(), terminal(cmd))
}

func (r *cliRuntime) chooseSetupProxy(cmd *cobra.Command, cfg config.Config, ref string) (func() error, error) {
	if ref != "" || cfg.ProxyEnabled != nil || len(cfg.Profiles) != 0 {
		return r.chooseProxy(cmd, cfg, ref)
	}
	profile, err := offerCxpProxy(cmd)
	if err != nil {
		return nil, err
	}
	if profile.ID == "" {
		return r.chooseProxy(cmd, cfg, ref)
	}
	stop, err := r.routeProfile(cmd.Context(), profile, cfg.Instances)
	if err != nil {
		return nil, err
	}
	err = r.writeProxy(func(s *config.Store) error {
		return s.Update(func(current *config.Config) error {
			enabled := true
			current.UpsertProfile(profile)
			current.ProxyEnabled = &enabled
			return nil
		})
	})
	if err != nil {
		return nil, errors.Join(err, stop())
	}
	return stop, nil
}

func (r *cliRuntime) setupFlow(cmd *cobra.Command) setup.Flow {
	return setup.Flow{
		Inspect:     func(ctx context.Context) (setup.Inventory, error) { return r.inventory(ctx, "inspect") },
		Login:       func(_ context.Context, p setup.LoginProvider) error { return r.login(cmd, p) },
		AddProvider: func(ctx context.Context, source string) error { return r.addProvider(ctx, terminal(cmd), source) },
		SaveDefault: r.saveDefault,
	}
}

func (r *cliRuntime) login(cmd *cobra.Command, p setup.LoginProvider) error {
	if p.APIKey {
		return r.loginAPIKey(cmd, p.ID)
	}
	args := []string{"auth", "login", p.ID}
	if r.proxyURL != "" {
		if err := terminal(cmd).Print("Open the Pi sign-in link in a browser configured to use %s.\n", r.proxyURL); err != nil {
			return err
		}
		args = append(args, "--no-browser")
	}
	if err := r.runPi(cmd, args); err != nil {
		return err
	}
	return r.runPi(cmd, []string{"auth", "check", "--provider", p.ID})
}

func (r *cliRuntime) loginAPIKey(cmd *cobra.Command, provider string) (err error) {
	if err := os.MkdirAll(r.agentDir, 0o700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(r.agentDir, ".login-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(stage)) }()
	args := []string{"auth", "login", provider, "--api-key"}
	if err := r.runPiScript(cmd, r.cli, args, "PI_CODING_AGENT_DIR="+stage); err != nil {
		return err
	}
	auth := filepath.Join(stage, "auth.json")
	if err := r.piJSON(cmd.Context(), nil, "probe-key", provider, auth); err != nil {
		return err
	}
	return setup.ImportPiCredential(r.agentDir, auth, provider)
}

func newRunCmd(o *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "run [profile] -- [cmd args...]",
		Short: "Run a command using direct mode or an SSH-backed local proxy",
		Args:  cobra.ArbitraryArgs, RunE: o.runLike,
	}
}

func (o *rootOptions) runLike(cmd *cobra.Command, args []string) (err error) {
	ref, argv, err := runArgs(args, cmd.ArgsLenAtDash())
	if err != nil {
		return err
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
	stop, err := r.chooseProxy(cmd, cfg, ref)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stop()); r.transport.CloseIdleConnections() }()
	if len(argv) > 0 && argv[0] != "pi" {
		return r.run(cmd, argv)
	}
	var closePi func() error
	defer func() {
		if closePi != nil {
			err = errors.Join(err, closePi())
		}
	}()
	if len(argv) == 1 && interactive(cmd) {
		flow := r.setupFlow(cmd)
		flow.PreparePi = func(ctx context.Context) error {
			var err error
			closePi, err = r.openPi(ctx)
			return err
		}
		if err := flow.Run(cmd.Context(), terminal(cmd)); err != nil {
			return err
		}
	} else if closePi, err = r.openPi(cmd.Context()); err != nil {
		return err
	}
	return r.runPiLauncher(cmd, argv[1:])
}

func runArgs(all []string, dash int) (string, []string, error) {
	before, after := all, []string{"pi"}
	if dash >= 0 {
		before = all[:dash]
		if dash < len(all) {
			after = all[dash:]
		}
	}
	switch len(before) {
	case 0:
		return "", after, nil
	case 1:
		return before[0], after, nil
	default:
		return "", nil, errors.New("unexpected args before -- (only profile is allowed)")
	}
}

func newDoctorCmd(o *rootOptions) *cobra.Command {
	return &cobra.Command{Use: "doctor", Short: "Check local Pi and proxy configuration", Args: cobra.NoArgs, RunE: o.doctor}
}

func (o *rootOptions) doctor(cmd *cobra.Command, _ []string) error {
	cfg, err := o.readConfig()
	if err != nil {
		return err
	}
	r, err := o.runtime()
	if err != nil {
		return err
	}
	mode := "direct"
	if cfg.ProxyEnabled == nil && len(cfg.Profiles) == 0 {
		mode = "not configured"
	} else if cfg.ProxyEnabled == nil || *cfg.ProxyEnabled {
		mode = "SSH"
	}
	if err := writeLine(cmd, "Proxy: %s\nConfig: %s\nPi agent directory: %s", mode, r.configPath, r.agentDir); err != nil {
		return err
	}
	if mode == "SSH" && len(cfg.Profiles) == 0 {
		return errors.New("SSH proxy mode requires a profile. Run `pih init`")
	}
	entry := os.Getenv("PIH_PI_ENTRY")
	if strings.TrimSpace(entry) == "" {
		return r.doctorManagedPi(cmd)
	}
	info, err := os.Stat(entry)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Pi entry %q is not a regular file", entry)
	}
	return writeLine(cmd, "Pi: %s", entry)
}
