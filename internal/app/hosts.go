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
	"github.com/baaaaaaaka/pi-helper/internal/local/hostctl"
)

const (
	hostSlots        = 8
	peakHostRSS      = 256 << 20
	hostMemoryBudget = hostSlots * peakHostRSS
	hostReapEvery    = 30 * time.Second
)

type PiRuntime struct {
	Node, Entry string
	Close       func() error
}

type hostPool struct {
	cfg     Config
	network Network
	log     *diagnostics
	ctl     *hostctl.Controller
	self    lease.Ident

	admissions piAdmissions
	compatible atomic.Bool
	runtimeMu  sync.Mutex
	runtime    PiRuntime
	mu         sync.Mutex
	active     map[string]*managedHost
	turns      map[int64]*managedHost
}

func newHostPool(cfg Config, network Network, log *diagnostics, self lease.Ident) (*hostPool, error) {
	h := &hostPool{cfg: cfg, network: network, log: log, self: self, active: make(map[string]*managedHost), turns: make(map[int64]*managedHost)}
	c, err := hostctl.New(hostctl.Config{MaxHosts: hostSlots, PeakRSS: peakHostRSS, MemoryBudget: hostMemoryBudget,
		Now: cfg.Now, Start: h.start, ReportCrash: func(hostctl.Crash) { log.failure("Pi host exit") }})
	h.ctl = c
	return h, err
}

func (h *hostPool) pi(ctx context.Context) (PiRuntime, error) {
	return h.cfg.OpenPi(ctx)
}

func (h *hostPool) modelRuntime(ctx context.Context) (PiRuntime, error) {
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
	pi, err := h.modelRuntime(ctx)
	return piagent.PiModels{Node: pi.Node, Entry: pi.Entry, Cwd: h.cfg.Home, AgentDir: h.cfg.AgentDir, CacheDir: h.cfg.CacheDir, Now: h.cfg.Now}, err
}

func (h *hostPool) acquire(ctx context.Context, conv int64, target session.SessionID, cwd string) (hostctl.Lease, error) {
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
	return h.ctl.Acquire(ctx, hostctl.Reservation{Session: target, Cwd: cwd, ConversationID: conv})
}

func (h *hostPool) Acquire(ctx context.Context, conv int64, target session.SessionID, cwd string) (piagent.HostLease, error) {
	if !h.admissions.begin() {
		return nil, piagent.ErrHostCapacity
	}
	lease, err := h.acquire(ctx, conv, target, cwd)
	if err != nil {
		h.admissions.end()
	}
	if errors.Is(err, hostctl.ErrCapacity) {
		return nil, piagent.ErrHostCapacity
	}
	if err != nil {
		return nil, err
	}
	return agentLease{Lease: lease, done: sync.OnceFunc(h.admissions.end)}, nil
}

type agentLease struct {
	hostctl.Lease
	done func()
}

func (l agentLease) Release() {
	l.Lease.Release()
	if l.done != nil {
		l.done()
	}
}

func (l agentLease) Endpoint() piagent.Endpoint {
	ep := l.Lease.Endpoint()
	return piagent.Endpoint{Socket: ep.Path, Token: ep.Token}
}

func (h *hostPool) Find(ctx context.Context, id session.SessionID) (piagent.HostLease, bool, error) {
	h.mu.Lock()
	host := h.active[id.Path]
	h.mu.Unlock()
	if host != nil && host.id == id {
		return pinExistingHost(host)
	}
	// Hosts can switch Pi sessions while their process and socket stay alive.
	for _, candidate := range h.hosts() {
		status, err := piagent.CheckHost(ctx, candidate.endpoint)
		if err != nil {
			h.log.failure("Pi host target lookup")
			continue
		}
		if status.Session == id {
			return pinExistingHost(candidate)
		}
	}
	return nil, false, ctx.Err()
}

func pinExistingHost(host *managedHost) (piagent.HostLease, bool, error) {
	lease, err := host.acquire(0)
	if errors.Is(err, hostctl.ErrHostExited) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return agentLease{Lease: lease}, true, nil
}

func (h *hostPool) terminal(ctx context.Context, selector string) (endpointLease, error) {
	if !h.admissions.begin() {
		return nil, hostctl.ErrCapacity
	}
	defer h.admissions.end()
	id, cwd, err := h.historyTerminalTarget(ctx, selector)
	if err != nil {
		return nil, err
	}
	ref, err := h.acquire(ctx, 0, id, cwd)
	if err != nil {
		if id.Path != "" && errors.Is(err, hostctl.ErrHostExited) {
			return nil, h.terminalStartError(id, err)
		}
		return nil, err
	}
	return ref, nil
}

func (h *hostPool) sessionDir(cwd string) (string, error) {
	if !filepath.IsAbs(cwd) {
		return "", errors.New("Pi working directory must be absolute")
	}
	key := strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimLeft(cwd, "/\\"))
	dir := filepath.Join(h.cfg.SessionsDir(), "--"+key+"--")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

func (h *hostPool) newPath(cwd string) (string, error) {
	dir, err := h.sessionDir(cwd)
	if err != nil {
		return "", err
	}
	name := strings.ReplaceAll(h.cfg.Now().UTC().Format(time.RFC3339Nano), ":", "-")
	return filepath.Join(dir, name+"_"+rand.Text()+".jsonl"), nil
}

func (h *hostPool) Fork(ctx context.Context, snapshot piagent.ForkSnapshot) (session.SessionID, error) {
	return h.ForkForCommand(ctx, snapshot, "")
}

func (h *hostPool) ForkForCommand(ctx context.Context, snapshot piagent.ForkSnapshot, command string) (session.SessionID, error) {
	if err := ctx.Err(); err != nil {
		return session.SessionID{}, err
	}
	if snapshot.Cwd == "" {
		_, cwd, err := readSession(snapshot.Parent.Path)
		if err != nil {
			return session.SessionID{}, err
		}
		snapshot.Cwd = cwd
	}
	dir, err := h.sessionDir(snapshot.Cwd)
	if err != nil {
		return session.SessionID{}, err
	}
	id := forkSessionID(command)
	child := session.SessionID{Path: filepath.Join(dir, "fork_"+id+".jsonl"), HeaderID: id}
	if command != "" {
		actual, _, err := checkSession(child)
		if err == nil || !errors.Is(err, os.ErrNotExist) {
			return actual, err
		}
	}
	if err := h.writeFork(snapshot, child); err != nil {
		return session.SessionID{}, err
	}
	actual, _, err := checkSession(child)
	return actual, err
}

func (h *hostPool) writeFork(snapshot piagent.ForkSnapshot, child session.SessionID) (err error) {
	manager, err := sessionlease.New(h.cfg.SessionsDir(), h.self, h.cfg.Now)
	if err != nil {
		return err
	}
	pathLease, err := manager.Acquire(child.Path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pathLease.Release()) }()
	writer, err := pathLease.Promote(hostSessionKey(h.cfg.SessionsDir(), child))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, writer.Release()) }()
	if err = snapshot.Write(child.Path, child.HeaderID, h.cfg.Now()); errors.Is(err, os.ErrExist) {
		_, _, err = checkSession(child)
	}
	return err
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
