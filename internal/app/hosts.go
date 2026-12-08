package app

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/baaaaaaaka/pi-helper/internal/local/hostctl"
)

const (
	hostSlots                             = 8
	peakHostRSS                           = 256 << 20
	hostMemoryBudget                      = hostSlots * peakHostRSS
	hostReapEvery                         = 30 * time.Second
	reserveHost      hostctl.DeliveryMode = "reserve"
)

type PiRuntime struct {
	Node, Entry string
	Close       func() error
}

type hostPool struct {
	cfg      Config
	proxyEnv []string
	log      *diagnostics
	ctl      *hostctl.Controller
	self     lease.Ident

	compatible atomic.Bool
	runtimeMu  sync.Mutex
	runtime    PiRuntime
	mu         sync.Mutex
	active     map[string]*managedHost
	turns      map[int64]*managedHost
}

func newHostPool(cfg Config, env []string, log *diagnostics, self lease.Ident) (*hostPool, error) {
	h := &hostPool{cfg: cfg, proxyEnv: env, log: log, self: self, active: make(map[string]*managedHost), turns: make(map[int64]*managedHost)}
	c, err := hostctl.New(hostctl.Config{MaxHosts: hostSlots, PeakRSS: peakHostRSS, MemoryBudget: hostMemoryBudget,
		Now: cfg.Now, Start: h.start, ReportCrash: func(hostctl.Crash) { log.failure("Pi host exit") }})
	h.ctl = c
	return h, err
}

func (h *hostPool) pi(ctx context.Context) (PiRuntime, error) {
	h.runtimeMu.Lock()
	defer h.runtimeMu.Unlock()
	if h.runtime.Node == "" {
		r, err := h.cfg.OpenPi(ctx)
		if err != nil {
			return PiRuntime{}, err
		}
		h.runtime = r
	}
	return h.runtime, nil
}

func (h *hostPool) models(ctx context.Context) (piagent.PiModels, error) {
	pi, err := h.pi(ctx)
	return piagent.PiModels{Node: pi.Node, Entry: pi.Entry, Cwd: h.cfg.Home, AgentDir: h.cfg.AgentDir, Now: h.cfg.Now}, err
}

type reservationKey struct{}

type hostReservation struct {
	cwd   string
	conv  int64
	lease *hostLease
}

func (h *hostPool) acquire(ctx context.Context, conv int64, target session.SessionID, cwd string) (*hostLease, error) {
	if target.Path == "" {
		if cwd == "" {
			cwd = h.cfg.Home
		}
		path, err := h.newPath(cwd)
		if err != nil {
			return nil, err
		}
		target.Path = path
	} else {
		var err error
		target, cwd, err = checkSession(target)
		if err != nil {
			return nil, err
		}
	}
	receipt := &hostReservation{cwd: cwd, conv: conv}
	if err := h.ctl.Deliver(context.WithValue(ctx, reservationKey{}, receipt), target.Path, hostctl.Delivery{Mode: reserveHost}); err != nil {
		return nil, err
	}
	if target.HeaderID != "" && target != receipt.lease.host.id {
		receipt.lease.Release()
		return nil, errors.New("Pi host opened a different session")
	}
	return receipt.lease, nil
}

func (h *hostPool) Acquire(ctx context.Context, conv int64, target session.SessionID, cwd string) (piagent.HostLease, error) {
	return h.acquire(ctx, conv, target, cwd)
}

func (h *hostPool) Find(_ context.Context, id session.SessionID) (piagent.HostLease, bool, error) {
	h.mu.Lock()
	host := h.active[id.Path]
	h.mu.Unlock()
	if host == nil || host.id != id {
		return nil, false, nil
	}
	lease, err := host.acquire(0)
	if errors.Is(err, hostctl.ErrHostExited) {
		return nil, false, nil
	}
	return lease, err == nil, err
}

func (h *hostPool) terminal(ctx context.Context, selector string) (endpointLease, error) {
	id, cwd, err := resolveSession(ctx, h.cfg.SessionsDir(), filepath.Join(h.cfg.RuntimeDir, "history.sqlite"), selector)
	if err != nil {
		return nil, err
	}
	ref, err := h.acquire(ctx, 0, id, cwd)
	if err != nil {
		if errors.Is(err, hostctl.ErrHostExited) {
			return nil, h.terminalStartError(id, err)
		}
		return nil, err
	}
	return terminalLease{ref}, nil
}

type terminalLease struct{ ref *hostLease }

func (l terminalLease) Endpoint() attach.Endpoint {
	ep := l.ref.Endpoint()
	return attach.Endpoint{Path: ep.Socket, Token: ep.Token}
}
func (l terminalLease) Release() { l.ref.Release() }

func (h *hostPool) newPath(cwd string) (string, error) {
	if !filepath.IsAbs(cwd) {
		return "", errors.New("Pi working directory must be absolute")
	}
	key := strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimLeft(cwd, "/\\"))
	dir := filepath.Join(h.cfg.SessionsDir(), "--"+key+"--")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	name := strings.ReplaceAll(h.cfg.Now().UTC().Format(time.RFC3339Nano), ":", "-")
	return filepath.Join(dir, name+"_"+rand.Text()+".jsonl"), nil
}

func (h *hostPool) Fork(ctx context.Context, snapshot piagent.ForkSnapshot) (_ session.SessionID, err error) {
	if err := ctx.Err(); err != nil {
		return session.SessionID{}, err
	}
	if snapshot.Cwd == "" {
		_, snapshot.Cwd, err = readSession(snapshot.Parent.Path)
		if err != nil {
			return session.SessionID{}, err
		}
	}
	path, err := h.newPath(snapshot.Cwd)
	if err != nil {
		return session.SessionID{}, err
	}
	manager, err := sessionlease.New(h.cfg.SessionsDir(), h.self, h.cfg.Now)
	if err != nil {
		return session.SessionID{}, err
	}
	pathLease, err := manager.Acquire(path)
	if err != nil {
		return session.SessionID{}, err
	}
	defer func() { err = errors.Join(err, pathLease.Release()) }()
	id := randomSessionID()
	writer, err := pathLease.Promote(id)
	if err != nil {
		return session.SessionID{}, err
	}
	defer func() { err = errors.Join(err, writer.Release()) }()
	return session.SessionID{Path: path, HeaderID: id}, snapshot.Write(path, id, h.cfg.Now())
}

func (h *hostPool) Kill(conv int64) {
	h.mu.Lock()
	host := h.turns[conv]
	h.mu.Unlock()
	if host != nil {
		if err := host.kill(); err != nil {
			h.log.failure("Pi host termination")
		}
	}
}

func (h *hostPool) Prepare(ctx context.Context) error { return ctx.Err() }
func (h *hostPool) Maintain()                         {}

// Close runs before the engine relinquishes Teams ownership. An idle Teams
// host can release its write lease while a local terminal keeps its host.
func (h *hostPool) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), hostStopLimit)
	defer cancel()
	var workers sync.WaitGroup
	for _, host := range h.hosts() {
		workers.Go(func() {
			if err := host.stopIdleTeamsHost(ctx); err != nil && !errors.Is(err, hostctl.ErrInUse) {
				h.log.failure("Teams Pi host shutdown")
			}
		})
	}
	workers.Wait()
}

func (h *hostPool) hosts() []*managedHost {
	h.mu.Lock()
	defer h.mu.Unlock()
	hosts := make([]*managedHost, 0, len(h.active))
	for _, host := range h.active {
		hosts = append(hosts, host)
	}
	return hosts
}

func (h *hostPool) close() error {
	hosts := h.hosts()
	var err error
	for _, host := range hosts {
		err = errors.Join(err, host.kill())
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostStopLimit)
	defer cancel()
	for _, host := range hosts {
		if wait := host.waitStopped(ctx); wait != nil {
			return errors.Join(err, wait)
		}
	}
	if h.runtime.Close != nil {
		err = errors.Join(err, h.runtime.Close())
	}
	return err
}

// Graceful shutdown waits on the child process. Keep that wait out of the
// local status scheduler so a slow Pi exit cannot stall status publication.
func (h *hostPool) reapLoop(ctx context.Context, work <-chan struct{}) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-work:
			h.reap(ctx)
		}
	}
}

func (h *hostPool) reap(ctx context.Context) {
	for _, host := range h.hosts() {
		if err := host.refresh(ctx); err != nil && ctx.Err() == nil {
			h.log.failure("Pi host status")
		}
	}
	if _, err := h.ctl.Reap(ctx); err != nil && ctx.Err() == nil {
		h.log.failure("Pi host reaping")
	}
}

func (h *hostPool) rss() int64 {
	var bytes int64
	for _, host := range h.hosts() {
		bytes += hostRSS(host.cmd.Process.Pid)
	}
	return bytes
}
