// Package hostctl owns the local pih-host lifecycle and slot reservations.
package hostctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	agentsession "github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const (
	IdleTimeout           = 5 * time.Minute
	maxContendingSessions = 1024
)

var (
	ErrCapacity   = errors.New("all host slots are in use")
	ErrInUse      = errors.New("host is no longer recoverable")
	ErrHostExited = errors.New("host exited unexpectedly")
)

type Activity struct {
	LastUsed                               time.Time
	Running, PendingInput, Question, Shell bool
}

func (a Activity) busy() bool {
	return a.Running || a.PendingInput || a.Question || a.Shell
}

type Delivery struct {
	InputID string
	Text    string
	Images  []Image
	Mode    DeliveryMode
}

type DeliveryMode string

const (
	Steer    DeliveryMode = "steer"
	FollowUp DeliveryMode = "follow_up"
)

type Image struct {
	MIMEType string
	Data     string
}

type Terminal = attach.Link

type Reservation struct {
	Session        agentsession.SessionID
	Cwd            string
	ConversationID int64
}

type Lease interface {
	Endpoint() attach.Endpoint
	Release()
}

// A Host owns its session write lease and replaces the previous terminal on
// successful Attach. Activity is a cached observation, safe for concurrent reads.
type Host interface {
	Attach(context.Context, attach.Size) (Terminal, error)
	Deliver(context.Context, Delivery) error
	Activity() Activity
	// StopIfIdle must recheck the observation and all blockers at the host,
	// save its draft and leaf, and confirm exit before returning nil. A veto
	// returns ErrInUse. LastUsed advances when activity starts or settles.
	StopIfIdle(context.Context, Activity) error
	Done() <-chan struct{}
	Err() error // valid after Done closes
}

type Crash struct {
	Key string
	Err error
}

type Config struct {
	MaxHosts              int
	MemoryBudget, PeakRSS int64
	Now                   func() time.Time
	// Process launches pih-host. Start substitutes a host for tests.
	Process *ProcessConfig
	// Start returns a ready host. A failed start leaves no process running.
	Start       func(context.Context, Reservation) (Host, error)
	ReportCrash func(Crash)
}

type Controller struct {
	cfg      Config
	limit    int
	mu       sync.Mutex
	used     int
	sessions map[string]*session
}

type session struct {
	mu       sync.Mutex
	key      string
	refs     int  // guarded by Controller.mu
	reserved bool // guarded by Controller.mu
	state    state
	host     *instance
	window   *window
	last     time.Time
}

type instance struct {
	Host
	planned bool // guarded by the session lock
}

func New(cfg Config) (*Controller, error) {
	if cfg.MaxHosts < 0 || cfg.MemoryBudget < 0 || cfg.PeakRSS <= 0 {
		return nil, errors.New("invalid host slot budget")
	}
	if cfg.Now == nil || cfg.ReportCrash == nil {
		return nil, errors.New("host clock and crash reporter are required")
	}
	if cfg.Start == nil {
		if cfg.Process == nil {
			return nil, errors.New("host process configuration is required")
		}
		if err := cfg.Process.validate(); err != nil {
			return nil, err
		}
		cfg.Start = cfg.Process.start
	}
	limit := int(min(int64(cfg.MaxHosts), cfg.MemoryBudget/cfg.PeakRSS))
	return &Controller{cfg: cfg, limit: limit, sessions: make(map[string]*session)}, nil
}

func (c *Controller) Used() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used
}

func (c *Controller) retain(key string) (*session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[key]
	if s == nil {
		if len(c.sessions)-c.used >= maxContendingSessions {
			return nil, ErrCapacity
		}
		s = &session{key: key}
		c.sessions[key] = s
	}
	s.refs++
	return s, nil
}

func (c *Controller) release(s *session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.refs--
	c.prune(s)
}

func (c *Controller) prune(s *session) {
	if s.refs == 0 && !s.reserved {
		delete(c.sessions, s.key)
	}
}

func (c *Controller) reserve(s *session) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.used >= c.limit {
		return false
	}
	c.used++
	s.reserved = true
	return true
}

func (c *Controller) free(s *session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.used--
	s.reserved = false
	c.prune(s)
}

func (c *Controller) ensure(ctx context.Context, s *session, req Reservation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.host != nil {
		select {
		case <-s.host.Done():
			c.forgetHost(s, s.host)
		default:
			return nil
		}
	}
	if !c.reserve(s) {
		if err := c.reserveAfterReap(ctx, s); err != nil {
			return err
		}
	}
	s.move(starting)
	h, err := c.cfg.Start(ctx, req)
	if err != nil {
		s.move(stopped)
		c.free(s)
		return err
	}
	s.host = &instance{Host: h}
	s.last = c.cfg.Now()
	s.move(idle)
	s.observe()
	go c.watch(s, s.host)
	return nil
}

func (c *Controller) watch(s *session, h *instance) {
	<-h.Done()
	s.mu.Lock()
	planned := h.planned
	c.forgetHost(s, h)
	s.mu.Unlock()
	if !planned {
		c.cfg.ReportCrash(Crash{Key: s.key, Err: errors.Join(ErrHostExited, h.Err())})
	}
}

func (c *Controller) forgetHost(s *session, h *instance) {
	if s.host == h {
		s.host, s.window = nil, nil
		s.move(stopped)
		c.free(s)
	}
}

// Acquire pins the requested host before it can be considered for reaping.
func (c *Controller) Acquire(ctx context.Context, req Reservation) (Lease, error) {
	s, err := c.lockHost(ctx, req)
	if err != nil {
		return nil, err
	}
	defer c.unlockHost(s)
	lease, err := c.reserveHost(s, req)
	if !errors.Is(err, ErrHostExited) {
		return lease, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	select {
	case <-s.host.Done():
	case <-waitCtx.Done():
		return nil, errors.Join(err, waitCtx.Err())
	}
	if err := c.ensure(ctx, s, req); err != nil {
		return nil, err
	}
	return c.reserveHost(s, req)
}

func (c *Controller) reserveHost(s *session, req Reservation) (Lease, error) {
	s.last = c.cfg.Now()
	host, ok := s.host.Host.(interface {
		Reserve(Reservation) (Lease, error)
	})
	if !ok {
		return nil, errors.New("host does not support leases")
	}
	lease, err := host.Reserve(req)
	s.observe()
	if err != nil {
		return nil, err
	}
	// A native quit withdraws the endpoint before the terminal is released.
	if _, err := os.Lstat(lease.Endpoint().Path); err != nil {
		lease.Release()
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrHostExited
		}
		return nil, err
	}
	return lease, nil
}

func (c *Controller) lockHost(ctx context.Context, req Reservation) (*session, error) {
	s, err := c.retain(req.Session.Path)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if err := c.ensure(ctx, s, req); err != nil {
		c.unlockHost(s)
		return nil, err
	}
	return s, nil
}

func (c *Controller) unlockHost(s *session) {
	s.mu.Unlock()
	c.release(s)
}

func (c *Controller) Deliver(ctx context.Context, key string, input Delivery) error {
	s, err := c.lockHost(ctx, Reservation{Session: agentsession.SessionID{Path: key}})
	if err != nil {
		return err
	}
	defer c.unlockHost(s)
	s.last = c.cfg.Now()
	err = s.host.Deliver(ctx, input)
	s.observe()
	return err
}

func (c *Controller) Attach(ctx context.Context, key string, size attach.Size) (Terminal, error) {
	if !size.Valid() {
		return nil, fmt.Errorf("invalid terminal size: %+v", size)
	}
	s, err := c.lockHost(ctx, Reservation{Session: agentsession.SessionID{Path: key}})
	if err != nil {
		return nil, err
	}
	defer c.unlockHost(s)
	endpoint, err := s.host.Attach(ctx, size)
	if err != nil {
		return nil, err
	}
	w := &window{Terminal: endpoint, session: s, now: c.cfg.Now}
	s.window = w
	s.last = c.cfg.Now()
	return w, nil
}

type window struct {
	Terminal
	session *session
	now     func() time.Time
}

func (w *window) Relay(ctx context.Context, console attach.Console, resized <-chan struct{}) (attach.Reason, error) {
	reason, err := w.Terminal.Relay(ctx, console, resized)
	w.releaseWhenClosed()
	return reason, err
}

func (w *window) Close() error {
	w.session.mu.Lock()
	defer w.session.mu.Unlock()
	err := w.Terminal.Close()
	w.releaseWhenClosedLocked()
	return err
}

func (w *window) releaseWhenClosed() {
	w.session.mu.Lock()
	defer w.session.mu.Unlock()
	w.releaseWhenClosedLocked()
}

func (w *window) releaseWhenClosedLocked() {
	select {
	case <-w.Done():
		w.release()
	default:
	}
}

func (w *window) release() {
	if w.session.window == w {
		w.session.window = nil
		w.session.last = w.now()
	}
}
