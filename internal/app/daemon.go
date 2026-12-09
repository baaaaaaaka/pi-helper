package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

const localSnapshotName = "local.json"

type Network struct {
	HTTP   *http.Client
	Assets *assets.Manager
	Env    []string
	Close  func() error
}

type TeamsStartMode string

const TeamsForeground TeamsStartMode = "foreground"

type Config struct {
	RuntimeDir, StateDir, AgentDir, CacheDir, Home string
	Host, HostEntry, Version                       string
	TeamsPathConfig, TeamsASRCommand               string
	Teams                                          *TeamsConfig
	PiUpgrader                                     engine.CodexUpgrader
	TeamsStart                                     TeamsStartMode
	Seam                                           *testseam.Seam
	Now                                            func() time.Time
	Log                                            io.Writer
	OpenPi                                         func(context.Context) (PiRuntime, error)
	StartNetwork                                   func(context.Context) (Network, error)
}

func (c Config) SessionsDir() string { return filepath.Join(c.AgentDir, "sessions") }

func (c Config) validate() error {
	for _, path := range [...]string{c.RuntimeDir, c.StateDir, c.AgentDir, c.CacheDir, c.Home, c.HostEntry} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return errors.New("pih daemon requires absolute, normalized paths")
		}
	}
	if c.Host == "" || c.Now == nil || c.Log == nil || c.OpenPi == nil || c.StartNetwork == nil {
		return errors.New("pih daemon requires host, clock, log and runtime configuration")
	}
	return nil
}

func Run(parent context.Context, cfg Config) (err error) {
	if err := cfg.validate(); err != nil {
		return err
	}
	log := &diagnostics{out: cfg.Log, now: cfg.Now, ticks: cfg.Seam != nil && os.Getenv("PIH_PERF_TICKS") == "1"}
	if cfg.Seam != nil {
		endTrace, traceErr := executionTrace(os.Getenv("PIH_PERF_TRACE"))
		if traceErr != nil {
			return traceErr
		}
		defer func() { err = errors.Join(err, endTrace()) }()
		stop, profileErr := cpuProfile(os.Getenv("PIH_PERF_PPROF"))
		if profileErr != nil {
			return profileErr
		}
		defer func() { err = errors.Join(err, stop()) }()
	}
	var hosts *hostPool
	broker, err := listenAttach(cfg.RuntimeDir, func(ctx context.Context, selector string) (endpointLease, error) {
		return hosts.terminal(ctx, selector)
	}, log)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, broker.close()) }()
	for _, dir := range [...]string{cfg.SessionsDir(), cfg.StateDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	network, err := cfg.StartNetwork(parent)
	if err != nil {
		return err
	}
	if network.Close != nil {
		defer func() { err = errors.Join(err, network.Close()) }()
	}
	self := lease.Local(cfg.Host, teamsBootID())
	hosts, err = newHostPool(cfg, network.Env, log, self)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, hosts.close()) }()
	broker.history = hosts.historyActivity
	return runDaemon(parent, cfg, network, self, log, broker, hosts)
}

func runDaemon(parent context.Context, cfg Config, network Network, self lease.Ident, log *diagnostics, broker *broker, hosts *hostPool) error {
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
	}()
	local := &localReport{cfg: cfg, self: self, mode: LocalOnly}
	brokerDone := make(chan error, 1)
	workers.Go(func() { brokerDone <- broker.run(ctx) })
	teamsExit := make(chan error, 1)
	if cfg.Teams != nil {
		local.observe(Standby, 0)
		var configDir string
		if cfg.TeamsPathConfig != "" {
			configDir = filepath.Dir(cfg.TeamsPathConfig)
		}
		teams := teamsRuntime{cfg: cfg.Teams, self: self, now: cfg.Now, http: network.HTTP, assets: network.Assets, proxyEnv: network.Env,
			log: log, seam: cfg.Seam, sessions: cfg.SessionsDir(), cache: cfg.CacheDir, version: cfg.Version,
			configDir: configDir, home: cfg.Home, asrCommand: cfg.TeamsASRCommand, start: cfg.TeamsStart,
			observe: local.observe, piUpgrader: cfg.PiUpgrader, agent: func(ctx context.Context) (engine.Agent, error) {
				models, err := hosts.models(ctx)
				if err != nil {
					return nil, err
				}
				return piagent.New(piagent.Config{Hosts: hosts, Pi: models, ResolveSession: func(id session.SessionID) (session.SessionID, error) {
					return resolveTeamSession(cfg.SessionsDir(), id)
				}}), nil
			}}
		workers.Go(func() {
			err := teams.run(ctx)
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, engine.ErrRestart) || cfg.TeamsStart == TeamsForeground || cfg.Teams.Mode == TeamsOnce {
				teamsExit <- err
				return
			}
			local.observe(Stopped, 0)
			log.failure("Teams engine")
		})
	}
	workers.Go(func() { local.run(ctx, hosts, log) })
	log.event("pih daemon ready")
	select {
	case <-parent.Done():
		return nil
	case err := <-teamsExit:
		return err
	case err := <-brokerDone:
		if parent.Err() != nil {
			return nil
		}
		return err
	}
}

type localReport struct {
	cfg  Config
	self lease.Ident
	mu   sync.Mutex
	mode Mode
	gen  int64
}

func (r *localReport) observe(mode Mode, generation int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mode, r.gen = mode, generation
}

func (r *localReport) run(ctx context.Context, hosts *hostPool, log *diagnostics) {
	path := filepath.Join(r.cfg.RuntimeDir, localSnapshotName)
	p := publisher{write: func(s Snapshot) error { return writeSnapshot(path, s) }}
	ticker := time.NewTicker(snapshotInterval)
	defer ticker.Stop()
	reap := time.NewTicker(hostReapEvery)
	defer reap.Stop()
	reapWork := make(chan struct{}, 1)
	var workers sync.WaitGroup
	workers.Go(func() { hosts.reapLoop(ctx, reapWork) })
	defer workers.Wait()
	signals, stop := stackSignals()
	defer stop()
	r.publish(&p, hosts, log)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			started := log.tickStart("local-status")
			r.publish(&p, hosts, log)
			log.tickEnd("local-status", &started)
		case <-reap.C:
			started := log.tickStart("host-reap")
			select {
			case reapWork <- struct{}{}:
			default:
			}
			log.tickEnd("host-reap", &started)
		case <-signals:
			if err := dumpGoroutines(r.cfg.RuntimeDir); err != nil {
				log.failure("Goroutine dump")
			}
		}
	}
}

func (r *localReport) publish(p *publisher, hosts *hostPool, log *diagnostics) {
	r.mu.Lock()
	s := Status{Mode: r.mode, Generation: r.gen, Host: r.self.Host, PID: r.self.PID,
		Hosts: hosts.ctl.Used(), Slots: hostSlots}
	r.mu.Unlock()
	if r.cfg.Teams != nil {
		s.Domain = r.cfg.Teams.Domain
	}
	s.RSSBytes = hosts.rss()
	s.Compatibility = "untested"
	if hosts.compatible.Load() {
		s.Compatibility = "verified"
	}
	if err := p.publish(r.cfg.Now(), s); err != nil {
		log.failure("Local snapshot publication")
	}
}

func LocalSnapshotPath(dir string) string { return filepath.Join(dir, localSnapshotName) }
