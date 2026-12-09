package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/manager"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/proc"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/stack"
	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func terminal(cmd *cobra.Command) setup.Terminal {
	return setup.Terminal{In: cmd.InOrStdin(), Out: cmd.ErrOrStderr()}
}

func interactive(cmd *cobra.Command) bool {
	f, ok := cmd.InOrStdin().(*os.File)
	return ok && isTerminalFile(f)
}

func (o *rootOptions) readConfig() (config.Config, error) {
	path, err := o.path()
	if err != nil {
		return config.Config{}, err
	}
	return config.LoadPathReadOnly(path)
}

func selectProfile(cfg config.Config, ref string) (config.Profile, error) {
	if ref != "" {
		if p, ok := cfg.FindProfile(ref); ok {
			return p, nil
		}
		return config.Profile{}, fmt.Errorf("profile %q not found", ref)
	}
	if len(cfg.Profiles) == 0 {
		return config.Profile{}, fmt.Errorf("no profiles found; run `pih init` (or run `pih` to create one)")
	}
	if len(cfg.Profiles) == 1 {
		return cfg.Profiles[0], nil
	}
	return config.Profile{}, fmt.Errorf("multiple profiles exist; specify one: `pih <profile>` or `pih run <profile> -- ...`")
}

func routeProfile(cfg config.Config, ref string) (config.Profile, error) {
	if ref == "" && ((cfg.ProxyEnabled != nil && !*cfg.ProxyEnabled) ||
		(cfg.ProxyEnabled == nil && len(cfg.Profiles) == 0)) {
		return config.Profile{}, nil
	}
	return selectProfile(cfg, ref)
}

func (r *cliRuntime) route(ctx context.Context, cfg config.Config, ref string) (func() error, error) {
	profile, err := routeProfile(cfg, ref)
	if err != nil {
		return nil, err
	}
	if profile.ID == "" {
		return func() error { return nil }, nil
	}
	return r.routeProfile(ctx, profile, cfg.Instances)
}

func (r *cliRuntime) routeProfile(ctx context.Context, profile config.Profile, records []config.Instance) (func() error, error) {
	reused, err := manager.FindReusableInstanceContext(ctx, records, profile.ID, manager.HealthClient{})
	if err != nil {
		return nil, err
	}
	if reused != nil {
		return func() error { return nil }, r.setProxy(fmt.Sprintf("http://127.0.0.1:%d", reused.HTTPPort))
	}
	s, err := stack.StartContext(ctx, profile, "pih-cli-"+profile.ID, stack.Options{})
	if err != nil {
		return nil, err
	}
	stop := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), closeLimit)
		defer cancel()
		return s.Close(ctx)
	}
	if err := r.setProxy(s.HTTPProxyURL()); err != nil {
		return nil, errors.Join(err, stop())
	}
	return stop, nil
}

func (r *cliRuntime) chooseProxy(cmd *cobra.Command, cfg config.Config, ref string) (func() error, error) {
	if ref != "" || !interactive(cmd) || cfg.ProxyEnabled != nil && (!*cfg.ProxyEnabled || len(cfg.Profiles) > 0) {
		return r.route(cmd.Context(), cfg, ref)
	}
	if len(cfg.Profiles) > 0 {
		return r.route(cmd.Context(), cfg, ref)
	}
	t := terminal(cmd)
	if err := t.Print("pih can route Pi traffic through an SSH tunnel when your network requires it.\nIf you don't need a proxy, choose \"no\" to connect directly.\n"); err != nil {
		return nil, err
	}
	yes, err := t.YesNo("Use SSH proxy for Pi?", "n")
	if err != nil {
		return nil, err
	}
	if yes {
		return r.enableProxy(cmd)
	}
	return func() error { return nil }, r.persistProxyPreference(false)
}

func (r *cliRuntime) enableProxy(cmd *cobra.Command) (func() error, error) {
	profile, err := createProfile(terminal(cmd), time.Now(), rand.Read)
	if err != nil {
		return nil, err
	}
	stop, err := r.routeProfile(cmd.Context(), profile, nil)
	if err != nil {
		return nil, err
	}
	err = r.writeProxy(func(s *config.Store) error { return s.PutProfile(profile) })
	if err == nil {
		err = r.persistProxyPreference(true)
	}
	if err != nil {
		return nil, errors.Join(err, stop())
	}
	return stop, nil
}

func (r *cliRuntime) persistProxyPreference(enabled bool) error {
	return r.writeProxy(func(s *config.Store) error {
		return s.ChangeSettings(func(cfg *config.Config) error {
			cfg.ProxyEnabled = &enabled
			return nil
		})
	})
}

func (r *cliRuntime) writeProxy(write func(*config.Store) error) error {
	s, err := config.NewStore(r.configPath)
	if err != nil {
		return err
	}
	return errors.Join(write(s), s.Close())
}

func createProfile(t setup.Terminal, now time.Time, random func([]byte) (int, error)) (config.Profile, error) {
	if err := t.Print("Proxy mode uses an SSH tunnel to reach Pi through your network.\nYou can use an existing SSH config host or enter SSH host, port, and username manually.\n"); err != nil {
		return config.Profile{}, err
	}
	host, err := t.Required("SSH host (required)")
	if err != nil {
		return config.Profile{}, err
	}
	port, err := t.Number("SSH port", 22, 1, 65535)
	if err != nil {
		return config.Profile{}, err
	}
	user, err := t.Required("SSH user (required)")
	if err != nil {
		return config.Profile{}, err
	}
	var id [16]byte
	if _, err := random(id[:]); err != nil {
		return config.Profile{}, err
	}
	return config.Profile{ID: hex.EncodeToString(id[:]), Name: user + "@" + host, Host: host, Port: port, User: user, CreatedAt: now}, nil
}

func newInitCmd(o *rootOptions) *cobra.Command {
	return &cobra.Command{Use: "init", Short: "Create an SSH profile", Args: cobra.NoArgs, RunE: o.initProxy}
}

func (o *rootOptions) initProxy(cmd *cobra.Command, _ []string) error {
	if !interactive(cmd) {
		return errors.New("interactive SSH profile setup requires a terminal; run `pih init` from an interactive shell before enabling proxy mode")
	}
	r, err := o.runtime()
	if err != nil {
		return err
	}
	p, err := createProfile(terminal(cmd), time.Now(), rand.Read)
	if err != nil {
		return err
	}
	stop, err := r.routeProfile(cmd.Context(), p, nil)
	if err != nil {
		return err
	}
	if err := stop(); err != nil {
		return err
	}
	if err := r.writeProxy(func(s *config.Store) error { return s.PutProfile(p) }); err != nil {
		return err
	}
	return writeLine(cmd, "Saved profile %q (%s)", p.Name, p.ID)
}

func newProxyCmd(o *rootOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "proxy", Short: "Manage long-lived proxy instances"}
	cmd.AddCommand(
		pending("start [profile]", "Start a long-lived proxy instance (daemon)", "detached proxy lifecycle"),
		pending("stop [instance-id]", "Stop a proxy instance", "detached proxy lifecycle"),
		&cobra.Command{Use: "list", Short: "List known proxy instances", Args: cobra.NoArgs, RunE: o.proxyList},
		&cobra.Command{Use: "prune", Short: "Remove dead proxy records, preserving live owners, startup leases and recovery blocks", Args: cobra.NoArgs, RunE: o.proxyPrune},
		&cobra.Command{Use: "reset", Aliases: []string{"clear"}, Short: "Clear saved proxy settings", Args: cobra.NoArgs, RunE: o.proxyReset},
		&cobra.Command{Use: "doctor", Short: "Check required external tools and basic configuration", Args: cobra.NoArgs, RunE: o.proxyDoctor},
	)
	return cmd
}

func (o *rootOptions) proxyList(cmd *cobra.Command, _ []string) error {
	cfg, err := o.readConfig()
	if err != nil {
		return err
	}
	if len(cfg.Instances) == 0 {
		return writeLine(cmd, "No proxy instances.")
	}
	for _, item := range cfg.Instances {
		if err := writeLine(cmd, "%s\t%s\t127.0.0.1:%d", item.ID, item.ProfileID, item.HTTPPort); err != nil {
			return err
		}
	}
	return nil
}

func (o *rootOptions) proxyPrune(cmd *cobra.Command, _ []string) error {
	cfg, err := o.readConfig()
	if err != nil {
		return err
	}
	now := time.Now()
	var dead []config.Instance
	for _, item := range cfg.Instances {
		if !item.RecoveryBudget.Blocked && !proc.IsAlive(item.DaemonPID) &&
			manager.IsProxyOwnerLeaseStale(item, now, manager.DefaultProxyOwnerLease, proc.IsAlive) {
			dead = append(dead, item)
		}
	}
	r, err := o.runtime()
	if err != nil || len(dead) == 0 {
		return err
	}
	return r.writeProxy(func(s *config.Store) error {
		n, err := s.DeleteUnchangedInstances(dead)
		if err != nil {
			return err
		}
		return writeLine(cmd, "Pruned %d proxy instances.", n)
	})
}

func (o *rootOptions) proxyReset(_ *cobra.Command, _ []string) error {
	cfg, err := o.readConfig()
	if err != nil || len(cfg.Profiles) == 0 && cfg.ProxyEnabled == nil {
		return err
	}
	r, err := o.runtime()
	if err != nil {
		return err
	}
	return r.writeProxy(func(s *config.Store) error {
		return s.Update(func(c *config.Config) error {
			if len(c.Instances) > 0 {
				return errors.New("stop proxy instances before resetting")
			}
			c.Profiles, c.ProxyEnabled = nil, nil
			return nil
		})
	})
}

func (o *rootOptions) proxyDoctor(cmd *cobra.Command, _ []string) error {
	if _, err := o.readConfig(); err != nil {
		return err
	}
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		return err
	}
	return writeLine(cmd, "ssh: %s", filepath.Clean(ssh))
}
