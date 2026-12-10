package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/asr"
	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"github.com/baaaaaaaka/pi-helper/internal/channel"
	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/core/skillcmd"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/baaaaaaaka/pi-helper/internal/core/voice"
	pihmath "github.com/baaaaaaaka/pi-helper/internal/math"
	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

type TeamsRunMode string

const TeamsOnce TeamsRunMode = "once"

// TeamsConfig is resolved without Graph requests. The engine binds the
// selected tenant and profile's token to a Graph account.
type TeamsConfig struct {
	Mode                    TeamsRunMode
	Registry                bool
	Full, Read              chteams.AuthConfig
	Anchor, Domain, Machine string
	Interval                time.Duration
}

func ResolveTeams(stateRoot, machine string) (*TeamsConfig, error) {
	full, err := chteams.ResolveAuthConfig("")
	var missing *channel.AuthRequired
	if errors.As(err, &missing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	token, err := chteams.ReadTokenCache(full.Cache)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if token.AccessToken == "" && token.RefreshToken == "" {
		return nil, nil
	}
	read, err := chteams.ResolveReadAuthConfig("")
	if err != nil {
		return nil, err
	}
	cfg := teamsScope(stateRoot, full.TenantID, chteams.AuthProfile())
	cfg.Full, cfg.Read, cfg.Machine = full, read, machine
	return &cfg, nil
}

func teamsScope(stateRoot, tenant, profile string) TeamsConfig {
	domain := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(tenant)+"\x00"+profile)))
	return TeamsConfig{Domain: domain, Anchor: filepath.Join(stateRoot, "teams", domain, "core.sqlite")}
}

func (c *TeamsConfig) SnapshotPath() string {
	return filepath.Join(filepath.Dir(c.Anchor), "status.json")
}

type teamsRuntime struct {
	cfg                      *TeamsConfig
	self                     lease.Ident
	sessions, cache, version string
	configDir, home          string
	asrCommand               string
	start                    TeamsStartMode
	now                      func() time.Time
	http                     *http.Client
	proxyEnv                 []string
	assets                   *assets.Manager
	log                      *diagnostics
	seam                     *testseam.Seam
	mail                     *exchange.Store
	hosts                    *hostPool
	piUpgrader               engine.CodexUpgrader
	updater                  engine.Updater
	observe                  func(Mode, int64)
}

func (r teamsRuntime) run(ctx context.Context) (err error) {
	mail, err := exchange.Open(r.cfg.Anchor)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, mail.Close()) }()
	r.mail = mail
	ctx, cancel := context.WithCancel(ctx)
	inboxDone := make(chan struct{})
	go func() {
		defer close(inboxDone)
		r.hostInbox().run(ctx)
	}()
	defer func() {
		cancel()
		<-inboxDone
	}()
	return r.runOwner(ctx)
}

func (r teamsRuntime) runOwner(ctx context.Context) error {
	return r.runOwnerWith(ctx, r.serve, waitTeamsStart)
}

func (r teamsRuntime) runOwnerWith(ctx context.Context, serve func(context.Context, *lease.Holder) error, wait func(context.Context, time.Duration) error) error {
	leaseCfg := lease.Config{Anchor: r.cfg.Anchor, Self: r.self, Timing: leaseTiming(r.seam), Wait: r.start != TeamsForeground, Clock: r.now,
		Report: r.reportStandby}
	for ctx.Err() == nil {
		holder, err := lease.Acquire(ctx, leaseCfg)
		if err != nil {
			return err
		}
		err = serve(ctx, holder)
		release := holder.Release()
		if release != nil {
			return errors.Join(err, release)
		}
		if r.start == TeamsForeground {
			return err
		}
		var retry *teamsStartupRetry
		switch {
		case lostOwnership(err):
			r.observe(Standby, 0)
		case errors.As(err, &retry):
			r.observe(Standby, 0)
			r.log.failure("Teams owner identity lookup")
			if err := wait(ctx, retry.delay); err != nil {
				return err
			}
		default:
			return err
		}
	}
	return ctx.Err()
}

type teamsStartupRetry struct {
	cause error
	delay time.Duration
}

func (e *teamsStartupRetry) Error() string { return e.cause.Error() }
func (e *teamsStartupRetry) Unwrap() error { return e.cause }

func ownerLookupError(err error) error {
	const retryDelay = 5 * time.Second
	if throttle, ok := channel.AsThrottled(err); ok {
		return &teamsStartupRetry{cause: err, delay: max(retryDelay, throttle.RetryAfter)}
	}
	var rejected *channel.Rejected
	if errors.As(err, &rejected) && !rejected.Permanent {
		return &teamsStartupRetry{cause: err, delay: retryDelay}
	}
	return err
}

func waitTeamsStart(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (r teamsRuntime) reportStandby(s lease.Standby) {
	mode := Standby
	if s.Reason == lease.ReasonDisabled {
		mode = Stopped
		rec, found, err := store.ReadStop(filepath.Dir(r.cfg.Anchor))
		if err != nil {
			r.log.failure("Teams stop record")
		} else if found && rec.Source == store.StopBySuperseded {
			r.log.event(rec.Reason())
		}
	}
	r.observe(mode, s.Gen)
	r.log.event("Teams lease: " + string(s.Reason))
	if errors.Is(s.Err, lease.ErrCorrupt) {
		r.log.limitedEvent(s.Err.Error())
	}
}

func lostOwnership(err error) bool {
	return errors.Is(err, lease.ErrDisabled) || errors.Is(err, lease.ErrFenced) ||
		errors.Is(err, store.ErrDisabled) || errors.Is(err, store.ErrFenced)
}

func (r teamsRuntime) serve(parent context.Context, holder *lease.Holder) (err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	go func() {
		select {
		case <-holder.Lost():
			cancel()
		case <-ctx.Done():
		}
	}()
	defer func() {
		if parent.Err() == nil {
			err = errors.Join(err, holder.Err())
		}
	}()
	if err := holder.WaitQuiet(ctx); err != nil {
		return err
	}
	st, err := openTeamsCoreStore(ctx, holder)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()
	if _, err := st.Acquire(store.Ident{Host: r.self.Host, PID: r.self.PID, BootID: r.self.Boot}); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Release()) }()
	return r.owned(ctx, holder, st)
}

func (r teamsRuntime) owned(ctx context.Context, holder *lease.Holder, st *store.Store) (err error) {
	client := r.http
	if r.seam != nil {
		client = r.seam.Client(client)
	}
	fenced := teamsFencedHTTPClient(client, st.Fence)
	progress := &channelProgress{base: fenced.Transport, now: r.now}
	fenced.Transport = progress
	renderer, err := pihmath.New(pihmath.Config{
		Assets: r.assets, Dir: filepath.Join(r.cache, "math"), Now: r.now, Env: r.proxyEnv, LogFailure: r.log.failure,
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, renderer.Close()) }()
	ch, err := r.openTeamsChannel(ctx, fenced, renderer, st)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, ch.Close()) }()
	renderer.Warm()
	tr := voice.New(asr.New(r.asrCommand, nil, asr.ManagedConfig{
		CacheDir: filepath.Join(r.cache, "asr"), Hostname: r.self.Host, HTTPClient: r.http,
		Logf: func(string, ...any) { r.log.failure("ASR maintenance") },
	}), "")
	defer func() { err = errors.Join(err, tr.Close()) }()
	skills := skillcmd.New(skillcmd.Options{
		ConfigDir: r.configDir, CacheDir: filepath.Join(r.cache, "skill-subscriptions"), HomeDir: r.home, Now: r.now,
	})
	defer func() { err = errors.Join(err, skills.Close()) }()
	ag, err := r.newAgent(ctx, st)
	if err != nil {
		return err
	}
	if err := r.relocateTeamSources(st); err != nil {
		return err
	}
	config := r.engineConfig(st, ch, ag, tr, holder.Plan())
	config.Skills = skills
	if err := r.configureRegistry(ctx, &config, ch); err != nil {
		r.log.event("Machine registry is off until the next start: " + err.Error())
	}
	notifier := &teamsWorkflowNotifier{st: st, mail: r.mail, client: fenced, log: r.log, dir: filepath.Dir(r.cfg.Anchor)}
	config.Notifier = notifier
	e, err := engine.New(config)
	if err != nil {
		return err
	}
	if err := notifier.applyPending(); err != nil {
		r.log.failure("Teams Workflow request")
	}
	r.observe(Owner, holder.Gen())
	r.log.event("Teams lease: owner")
	return r.runEngine(ctx, e, notifier, holder.Gen(), progress)
}

func (r teamsRuntime) relocateTeamSources(st *store.Store) error {
	sources, err := st.SourcesOutside(r.sessions)
	if err != nil {
		return err
	}
	for _, src := range sources {
		thread, err := piagent.ParseThreadID(src.ThreadID)
		if err != nil || thread.HeaderID == "" {
			continue
		}
		id, err := resolveTeamSession(r.sessions, session.SessionID{Path: src.Path, HeaderID: thread.HeaderID})
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				r.log.failure("Teams mirror source relocation")
			}
			continue
		}
		if id.Path != src.Path {
			if err := st.Update(func(tx *store.Tx) error { return tx.RelocateSource(src.ID, src.Path, id.Path) }); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r teamsRuntime) openTeamsChannel(ctx context.Context, client *http.Client, renderer chteams.MathRenderer, st *store.Store) (*chteams.Adapter, error) {
	cfg := r.cfg
	c := chteams.Config{HTTP: client, Tokens: chteams.NewDelegatedAuth(cfg.Full, client), TenantID: cfg.Full.TenantID,
		SharePointHosts: chteams.SharePointHostsFromEnv(os.Getenv("PIH_TEAMS_ALLOWED_SHAREPOINT_HOSTS")),
		Math:            renderer, Now: r.now}
	if cfg.Read.ClientID != cfg.Full.ClientID {
		c.ReadTokens = chteams.NewDelegatedAuth(cfg.Read, client)
		c.ReadFallback = true
	}
	ch, err := chteams.New(c)
	if err != nil {
		return nil, err
	}
	if err := bindAccount(ctx, st, ch); err != nil {
		return nil, errors.Join(err, ch.Close())
	}
	return ch, nil
}

func bindAccount(ctx context.Context, st *store.Store, ch *chteams.Adapter) error {
	const key = "scope_id"
	id, _, err := ch.Owner(ctx)
	if err != nil {
		return ownerLookupError(err)
	}
	if id == "" {
		return errors.New("Teams Graph did not identify the signed-in account")
	}
	return st.Update(func(tx *store.Tx) error {
		previous, exists, err := tx.Meta(key)
		if err != nil {
			return err
		}
		if exists && previous != id {
			return errors.New("Teams state is bound to a different account; select a separate Teams profile")
		}
		return tx.SetMeta(key, id)
	})
}

func (r teamsRuntime) engineConfig(st *store.Store, ch *chteams.Adapter, ag engine.Agent, tr engine.Transcriber, plan lease.Plan) engine.Config {
	timing, readRate := engineTiming(r.seam)
	if r.cfg.Interval > 0 {
		timing = teamsPollIntervalTiming(timing, r.cfg.Interval)
	}
	var observe func(string, engine.TickSample)
	if r.log.ticks {
		observe = r.log.observeTick
	}
	clock, delivered := r.seam.SilenceClock(r.home)
	return engine.Config{Store: st, Channel: ch, ChannelName: "teams", Agent: ag, Transcriber: tr,
		ObserveTick:    observe,
		ReadDiagnostic: r.log.limitedEvent,
		SilenceClock:   clock, SilenceInputDelivered: delivered,
		Now: r.now, Timing: timing, ReadRate: readRate, Machine: r.cfg.Machine, Host: r.self.Host,
		Version: r.version, TakeoverWhy: plan.Why, SessionsDir: r.sessions,
		FilesDir: r.filesDir(), ActivityScan: true,
		CodexUpgrader: r.piUpgrader, Updater: r.updater, Defaults: setup.PiDefaults{AgentDir: filepath.Dir(r.sessions)}}
}

func (r teamsRuntime) runEngine(ctx context.Context, e *engine.Engine, notifier *teamsWorkflowNotifier, gen int64, progress *channelProgress) error {
	ctx, cancel := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		r.runMailbox(ctx, notifier, mailboxOwner{e, notifier.st})
	}()
	defer func() {
		cancel()
		<-workerDone
	}()
	if r.cfg.Mode == TeamsOnce {
		return r.runOnce(ctx, e, notifier.st, notifier.mail, gen, progress)
	}
	return r.publishEngine(ctx, e, notifier.st, gen, progress)
}

// Keep the status reader outside the business database and the Teams loops.
func (r teamsRuntime) publishEngine(ctx context.Context, e *engine.Engine, st *store.Store, gen int64, progress *channelProgress) error {
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		defer close(done)
		r.publishTeamsStatus(ctx, st, gen, progress)
	}()
	err := e.Run(ctx)
	cancel()
	<-done
	return err
}

func (r teamsRuntime) publishTeamsStatus(ctx context.Context, st *store.Store, gen int64, progress *channelProgress) {
	p := publisher{write: func(s Snapshot) error {
		if err := r.checkSnapshotOwner(gen); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return writeSnapshot(r.cfg.SnapshotPath(), s)
	}}
	ticker := time.NewTicker(snapshotInterval)
	defer ticker.Stop()
	var cached teamsStatusCache
	for ctx.Err() == nil {
		started := r.log.tickStart("teams-status")
		now := r.now()
		status, err := r.cachedTeamsStatus(st, &cached, gen, now)
		status.LastRead = observedAt(progress.lastRead.Load())
		status.LastWrite = observedAt(progress.lastWrite.Load())
		if err != nil {
			r.log.failure("Teams snapshot query")
		} else if err := p.publish(now, status); err != nil {
			r.log.failure("Teams snapshot publication")
		}
		if err := cached.bindings.publish(ctx, st, gen, now, func(s historyBindingsSnapshot) error {
			if err := r.checkSnapshotOwner(gen); err != nil {
				return err
			}
			return writeHistoryBindings(r.cfg.historyBindingsPath(), s)
		}); err != nil && ctx.Err() == nil {
			r.log.failure("Teams history bindings")
		}
		r.log.tickEnd("teams-status", &started)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// A snapshot is diagnostic. Read the lease without taking the holder's
// I/O lock, which the heartbeat and fenced Graph writes also need.
func (r teamsRuntime) checkSnapshotOwner(gen int64) error {
	info, err := lease.Read(r.cfg.Anchor)
	if err != nil {
		return err
	}
	if !info.HeadOK || info.HeadGen != gen || info.Head.Host != r.self.Host ||
		info.Head.PID != r.self.PID || info.Head.State != lease.Active {
		return store.ErrFenced
	}
	return nil
}

type teamsStatusCache struct {
	status   Status
	bindings historyBindingsPublisher
}

func (r teamsRuntime) cachedTeamsStatus(st *store.Store, cached *teamsStatusCache, gen int64, now time.Time) (Status, error) {
	select {
	case <-st.Changes():
		cached.status = Status{}
		cached.bindings.dirty = true
	default:
	}
	if cached.status.Mode == "" {
		status, err := r.teamsStatus(st, gen, now)
		if err != nil {
			return Status{}, err
		}
		cached.status = status
	}
	status := cached.status
	if !now.Before(status.ReadGateUntil) {
		status.ReadGateUntil = time.Time{}
	}
	if !now.Before(status.WriteGateUntil) {
		status.WriteGateUntil = time.Time{}
	}
	return status, nil
}

func (r teamsRuntime) teamsStatus(st *store.Store, gen int64, now time.Time) (Status, error) {
	status := Status{Mode: Owner, Domain: r.cfg.Domain, Host: r.self.Host, PID: r.self.PID, Generation: gen}
	var err error
	status.Teams, err = ReadTeamsDetails(st)
	if err != nil {
		return status, err
	}
	status.Workflow, err = ReadWorkflow(st)
	if err != nil {
		return status, err
	}
	status.Running = status.Teams.Running
	status.Queued = status.Teams.Queued
	gates, err := st.Gates(now.UnixMilli())
	if err != nil {
		return status, err
	}
	for _, gate := range gates {
		switch gate.Key {
		case store.AccountReadGate("teams"):
			status.ReadGateUntil = time.UnixMilli(gate.Until).UTC()
		case store.AccountWriteGate("teams"):
			status.WriteGateUntil = time.UnixMilli(gate.Until).UTC()
		}
	}
	return status, nil
}
