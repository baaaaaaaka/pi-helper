package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/baaaaaaaka/pi-helper/internal/local/hostctl"
	"github.com/baaaaaaaka/pi-helper/node/pih-control"
)

const (
	hostStartLimit = 30 * time.Second
	hostStopLimit  = 5 * time.Second
	pihHostReady   = "PIH_HOST_READY"
)

type managedHost struct {
	pool     *hostPool
	cmd      *exec.Cmd
	id       session.SessionID
	endpoint piagent.Endpoint
	runtime  PiRuntime
	done     chan struct{}
	err      error
	mu       sync.Mutex
	status   piagent.HostStatus
	pins     int
	teams    bool
	stopping bool
}

func (h *hostPool) start(ctx context.Context, req hostctl.Reservation) (hostctl.Host, error) {
	path := req.Session.Path
	ctx, cancel := context.WithTimeout(ctx, hostStartLimit)
	defer cancel()
	dir, err := os.MkdirTemp(h.cfg.RuntimeDir, "h-")
	if err != nil {
		return nil, err
	}
	ep := piagent.Endpoint{Socket: filepath.Join(dir, "s"), Token: rand.Text()}
	host, err := h.spawn(ctx, ep, req, dir)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	select {
	case <-host.Done():
		err = errors.Join(hostctl.ErrHostExited, host.Err())
	default:
		h.active[path] = host
		h.compatible.Store(true)
	}
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return host, nil
}

func (h *hostPool) spawn(ctx context.Context, ep piagent.Endpoint, req hostctl.Reservation, dir string) (_ *managedHost, err error) {
	pi, err := h.pi(ctx)
	if err != nil {
		return nil, errors.Join(err, os.Remove(dir))
	}
	var started bool
	defer func() {
		if !started {
			err = errors.Join(err, closeHostRuntime(pi.Close), os.Remove(dir))
		}
	}()
	env, stop, err := h.hostEnvironment(ctx)
	if err != nil {
		return nil, err
	}
	closePi := pi.Close
	pi.Close = func() error { return errors.Join(closeHostRuntime(closePi), closeHostRuntime(stop)) }
	cmd, err := h.hostCommand(ctx, pi, ep, req, env)
	if err != nil {
		return nil, err
	}
	cmd.WaitDelay = hostStopLimit
	isolateHost(cmd)
	ready := make(chan struct{})
	cmd.Stdout = &readyMarker{ready: ready}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	started = true
	path := req.Session.Path
	host := &managedHost{pool: h, cmd: cmd, id: session.SessionID{Path: path}, endpoint: ep, runtime: pi, done: make(chan struct{})}
	go host.wait(dir, path)
	if err := host.awaitReady(ctx, ready, req.Session); err != nil {
		return nil, errors.Join(err, host.forceStop())
	}
	return host, nil
}

func closeHostRuntime(close func() error) error {
	if close != nil {
		return close()
	}
	return nil
}

func (h *hostPool) hostEnvironment(ctx context.Context) ([]string, func() error, error) {
	if h.network.HostEnv == nil {
		return h.network.Env, nil, nil
	}
	return h.network.HostEnv(ctx)
}

func (h *hostPool) hostCommand(ctx context.Context, pi PiRuntime, ep piagent.Endpoint, req hostctl.Reservation, env []string) (*exec.Cmd, error) {
	path, cwd := req.Session.Path, req.Cwd
	// V8's two idle compactions fall in the same one-second CPU window.
	// The first recovers the bulk of the memory used during Pi startup.
	cmd := exec.Command(pi.Node, nodecache.PiGCFlag, h.cfg.HostEntry, ep.Socket, cwd, h.cfg.SessionsDir(), path, "--restore")
	cmd.Dir = cwd
	cmd.Env = append(cmd.Environ(), env...)
	cmd.Env = append(cmd.Env, "PIH_HOST_READY=1", "PIH_PI_ENTRY="+pi.Entry, "PI_CODING_AGENT_DIR="+h.cfg.AgentDir,
		"PIH_COMPILE_CACHE_ROOT="+nodecache.Root(h.cfg.CacheDir), "PIH_STATE_DIR="+h.cfg.StateDir,
		"PIH_HOST_TOKEN="+ep.Token, "PIH_HOST_ID="+h.self.Host)
	// A host opened from the terminal can later receive Teams turns.
	if h.cfg.Teams != nil {
		env, err := teamsPiChildEnv(h.self.PID, os.Getenv("PIH_CLI_PATH"), os.Executable)
		if err != nil {
			h.log.failure("Resolve Teams Pi helper CLI")
		}
		cmd.Env = append(cmd.Env, env...)
	}
	if req.ConversationID != 0 && h.cfg.TeamsPathConfig != "" {
		if err := teamsHostPath(ctx, h.cfg.TeamsPathConfig, cmd); err != nil {
			return nil, err
		}
	}
	return cmd, nil
}

func teamsHostPath(ctx context.Context, config string, cmd *exec.Cmd) error {
	policy, err := LoadTeamsPath(ctx, config)
	if err != nil {
		return err
	}
	path, _, err := policy.Resolve(ctx, cmd.Dir, os.Getenv("PATH"))
	if err != nil {
		return err
	}
	cmd.Env = append(cmd.Env, "PATH="+path)
	return nil
}

func (h *managedHost) awaitReady(ctx context.Context, ready <-chan struct{}, want session.SessionID) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-h.done:
		return errors.Join(hostctl.ErrHostExited, h.err)
	case <-ready:
		id, err := piagent.HostIdentity(ctx, h.endpoint)
		if err != nil {
			return err
		}
		if id.Path != want.Path || (want.HeaderID != "" && id.HeaderID != want.HeaderID) {
			return errors.New("Pi host bound to an unexpected session")
		}
		h.id = id
		return nil
	}
}

func (h *managedHost) wait(dir, path string) {
	err := h.cmd.Wait()
	if h.runtime.Close != nil {
		err = errors.Join(err, h.runtime.Close())
	}
	remove := os.Remove(h.endpoint.Socket)
	if errors.Is(remove, os.ErrNotExist) {
		remove = nil
	}
	h.err = errors.Join(err, remove, os.Remove(dir))
	h.pool.mu.Lock()
	if h.pool.active[path] == h {
		delete(h.pool.active, path)
	}
	close(h.done)
	h.pool.mu.Unlock()
}

type readyMarker struct {
	ready chan struct{}
	line  [len(pihHostReady)]byte
	size  int
}

func (r *readyMarker) Write(data []byte) (int, error) {
	if r.ready == nil {
		return len(data), nil
	}
	for _, ch := range data {
		if ch == '\n' {
			if r.size == len(r.line) && string(r.line[:]) == pihHostReady {
				close(r.ready)
				r.ready = nil
				break
			}
			r.size = 0
		} else if r.size <= len(r.line) {
			if r.size < len(r.line) {
				r.line[r.size] = ch
			}
			r.size++
		}
	}
	return len(data), nil
}

func (h *managedHost) Done() <-chan struct{} { return h.done }
func (h *managedHost) Err() error            { return h.err }

func (h *managedHost) kill() error {
	select {
	case <-h.Done():
		return nil
	default:
		return killHost(h.cmd)
	}
}

func (h *managedHost) waitStopped(ctx context.Context) error {
	select {
	case <-h.Done():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *managedHost) forceStop() error {
	if err := h.kill(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostStopLimit)
	defer cancel()
	return h.waitStopped(ctx)
}

func (h *managedHost) Attach(ctx context.Context, size attach.Size) (hostctl.Terminal, error) {
	return attach.Open(ctx, h.attachEndpoint(), size)
}

func (h *managedHost) attachEndpoint() attach.Endpoint {
	return attach.Endpoint{Path: h.endpoint.Socket, Token: h.endpoint.Token,
		Target: attach.SessionTarget{Path: h.id.Path, ID: h.id.HeaderID}}
}

func (h *managedHost) Deliver(context.Context, hostctl.Delivery) error {
	return errors.New("Pi host input requires the agent adapter")
}

func (h *managedHost) Reserve(req hostctl.Reservation) (hostctl.Lease, error) {
	if req.Session.HeaderID != "" && req.Session != h.id {
		return nil, errors.New("Pi host opened a different session")
	}
	ref, err := h.acquire(req.ConversationID)
	if err != nil {
		return nil, err
	}
	ref.target = req.Session
	if req.Session.HeaderID == "" {
		ref.target = h.id
	}
	return ref, nil
}

func (h *managedHost) Activity() hostctl.Activity {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.activity()
}

func (h *managedHost) activity() hostctl.Activity {
	s := h.status
	a := hostctl.Activity{Running: s.Running || s.Attached || h.pins > 0, PendingInput: s.PendingInput, Question: s.Question, Shell: s.Shell}
	if s.LastUsed > 0 {
		a.LastUsed = time.UnixMilli(s.LastUsed)
	}
	return a
}

func (h *managedHost) refresh(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping {
		return nil
	}
	status, err := piagent.CheckHost(ctx, h.endpoint)
	if err == nil {
		h.status = status
	}
	return err
}

func (h *managedHost) stopIdleTeamsHost(ctx context.Context) error {
	h.mu.Lock()
	eligible := h.teams && h.pins == 0 && !h.stopping
	h.mu.Unlock()
	if !eligible {
		return nil
	}
	if err := h.refresh(ctx); err != nil {
		return err
	}
	return h.StopIfIdle(ctx, h.Activity())
}

func (h *managedHost) StopIfIdle(ctx context.Context, expected hostctl.Activity) error {
	h.mu.Lock()
	if h.pins != 0 || h.stopping || !h.status.Idle || h.activity() != expected {
		h.mu.Unlock()
		return hostctl.ErrInUse
	}
	h.stopping = true
	token := h.status.Token
	h.mu.Unlock()
	stopping, err := piagent.StopHostIfIdle(ctx, h.endpoint, token)
	if err != nil || !stopping {
		h.mu.Lock()
		h.stopping = false
		h.mu.Unlock()
		if err == nil {
			err = hostctl.ErrInUse
		}
		return err
	}
	timer := time.NewTimer(hostStopLimit)
	defer timer.Stop()
	select {
	case <-h.Done():
		return h.Err()
	case <-timer.C:
		return h.forceStop()
	}
}

func (h *managedHost) acquire(conv int64) (*hostLease, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping {
		return nil, hostctl.ErrHostExited
	}
	select {
	case <-h.done:
		return nil, hostctl.ErrHostExited
	default:
	}
	h.pins++
	if conv != 0 {
		h.teams = true
		h.pool.mu.Lock()
		h.pool.turns[conv] = h
		h.pool.mu.Unlock()
	}
	return &hostLease{host: h, conv: conv}, nil
}

type hostLease struct {
	host   *managedHost
	conv   int64
	target session.SessionID
	once   sync.Once
}

func (l *hostLease) Endpoint() attach.Endpoint {
	ep := l.host.attachEndpoint()
	if l.target.HeaderID != "" {
		ep.Target = attach.SessionTarget{Path: l.target.Path, ID: l.target.HeaderID}
	}
	return ep
}

func (l *hostLease) Release() {
	l.once.Do(func() {
		l.host.mu.Lock()
		defer l.host.mu.Unlock()
		l.host.pins--
		if l.conv != 0 {
			pool := l.host.pool
			pool.mu.Lock()
			if pool.turns[l.conv] == l.host {
				delete(pool.turns, l.conv)
			}
			pool.mu.Unlock()
		}
	})
}

func forkSessionID(command string) string {
	var bytes [16]byte
	if command == "" {
		rand.Read(bytes[:])
		bytes[6] = (bytes[6] & 0xf) | 0x40
	} else {
		digest := sha256.Sum256([]byte(command))
		copy(bytes[:], digest[:])
		bytes[6] = (bytes[6] & 0xf) | 0x80
	}
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", bytes[:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:])
}
