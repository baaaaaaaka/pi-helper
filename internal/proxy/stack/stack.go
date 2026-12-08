package stack

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/hoststate"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
)

type Options struct {
	// BrokerID and BrokerEpoch are persisted daemon identity values. They are
	// exposed by the health endpoint so a replacement process can be
	// distinguished from a stale listener using the same instance record.
	BrokerID       string
	BrokerEpoch    string
	SocksPort      int
	HTTPListenAddr string
	Routes         *localproxy.HostRoutes

	SocksReadyTimeout time.Duration

	MaxRestarts     int
	RestartBackoff  time.Duration
	TunnelStopGrace time.Duration
	RestartWindow   time.Duration
	// MaxRequestFailureRecoveries bounds recovery attempts triggered by
	// upstream request failures separately from tunnel-exit restarts.
	MaxRequestFailureRecoveries int
	RequestFailureWindow        time.Duration
	// RequestFailureConfirmations requires independent request/probe evidence
	// before a shared backend is replaced. The request failure itself counts
	// as the first observation and a failed active-backend probe counts as the
	// second, so the default does not add an extra network round trip.
	RequestFailureConfirmations int
	// RequestFailureAdmissionWindow bounds how long a burst may accumulate
	// confirmations. A later failure starts a fresh flight instead of joining
	// an old outage and causing a delayed recovery storm.
	RequestFailureAdmissionWindow time.Duration
	// ProbeInterval controls the low-cost local SOCKS readiness probe. A long
	// gap between probes is treated as a sleep/resume event and triggers the
	// stronger remote-path probe before recovery is attempted.
	ProbeInterval time.Duration
	// RouteProbe, when set, verifies a concrete target through the active SOCKS
	// backend. Production stacks install the real ProbeSOCKS5Target function;
	// tests that construct a monitor with an in-memory tunnel can leave it nil
	// and exercise local SOCKS readiness without making external connections.
	RouteProbe func(context.Context, string, string, int, time.Duration) error
	// RouteTargetHost/Port identify the actual destination that proves the
	// tunnel's capability. They are explicit because an SSH config alias or a
	// ProxyJump endpoint is not necessarily the route target itself.
	RouteTargetHost string
	RouteTargetPort int
	// RecoveryBudget and PersistRecoveryBudget make the circuit breaker survive
	// daemon and native-supervisor replacement. The callback must be fenced by
	// the owning broker epoch/token by the caller.
	RecoveryBudget        config.ProxyRecoveryBudget
	PersistRecoveryBudget func(config.ProxyRecoveryBudget) error
	// Now is an optional clock used by the monitor when deciding whether a
	// probe interval contains a sleep/resume-sized gap. Production uses
	// time.Now; CI fault labs can advance a deterministic clock without
	// suspending the runner or changing its network interfaces.
	Now func() time.Time
	// HostObserver supplies user-mode power/network lifecycle hints. Events are
	// advisory; host/backend probes remain the source of truth.
	HostObserver hoststate.Observer
	// HostProbe is the host-network admission gate used after wake/network
	// events. It must be cheap and bounded; nil uses the built-in probe.
	HostProbe        func(context.Context) error
	HostProbeTimeout time.Duration
	newTunnel        func(config.Profile, int) (tunnelProcess, error)
}

type Stack struct {
	InstanceID string
	Profile    config.Profile

	SocksPort int
	HTTPAddr  string
	HTTPPort  int

	proxy  *localproxy.HTTPProxy
	router *localproxy.GenerationRouter
	tunnel tunnelProcess

	hostObserver hoststate.Observer
	hostEvents   <-chan hoststate.Event
	hostProbe    func(context.Context) error

	hostMu          sync.RWMutex
	powerState      hoststate.PowerState
	networkState    hoststate.NetworkState
	hostReady       bool
	lastHostEventAt time.Time
	hostProbeAt     time.Time
	hostProbeCount  uint64
	recoveryGen     uint64

	recoveryMu     sync.Mutex
	recoveryCancel context.CancelFunc
	candidate      tunnelProcess
	lifecycleMu    sync.Mutex

	tunnelMu sync.Mutex
	socksMu  sync.RWMutex
	// setProxySocksAddr is owned by the HTTP proxy setup and lets health
	// checks follow the active backend when recovery moves the SOCKS listener
	// to a temporary candidate port.
	setProxySocksAddr   func(string)
	setRecoveryState    func(string, error)
	recordRouteEvidence func(string, error)
	setHostState        func(hoststate.PowerState, hoststate.NetworkState, bool, time.Time, time.Time, uint64, uint64, bool)

	fatalCh   chan error
	stopCh    chan struct{}
	probeCh   chan struct{}
	failureCh chan error

	closeMu   sync.Mutex
	closing   bool
	closeDone chan struct{}
	closeErr  error

	closeHook func()

	budgetMu              sync.Mutex
	recoveryBudget        config.ProxyRecoveryBudget
	persistRecoveryBudget func(config.ProxyRecoveryBudget) error
}

type tunnelProcess interface {
	Start() error
	Stop(time.Duration) error
	Done() <-chan struct{}
	Wait() error
}

// proxySetup holds the local HTTP proxy components created by setupHTTPProxy.
type proxySetup struct {
	proxy               *localproxy.HTTPProxy
	router              *localproxy.GenerationRouter
	httpAddr            string
	httpPort            int
	setSocksAddr        func(string)
	probeCh             chan struct{}
	failureCh           chan error
	setRecoveryState    func(string, error)
	recordRouteEvidence func(string, error)
	setHostState        func(hoststate.PowerState, hoststate.NetworkState, bool, time.Time, time.Time, uint64, uint64, bool)
}

type proxyHealthState struct {
	now             func() time.Time
	mu              sync.RWMutex
	recovery        string
	lastProbeAt     time.Time
	lastProbeError  string
	probeCount      uint64
	recoveryCount   uint64
	backendFailures uint64
	routeEvidence   map[string]localproxy.RouteEvidence
	powerState      hoststate.PowerState
	networkState    hoststate.NetworkState
	hostReady       bool
	lastHostEventAt time.Time
	hostProbeAt     time.Time
	hostProbeCount  uint64
	recoveryGen     uint64
	candidateActive bool
	lastRecovery    string
}

type requestFailureKind string

const (
	requestFailureTransient requestFailureKind = "transient"
	requestFailureTarget    requestFailureKind = "target"
	requestFailureIgnored   requestFailureKind = "ignored"
)

type requestFailureGate struct {
	count int
	since time.Time
}

// ErrRecoveryBudgetBlocked is returned before opening any listener or SSH
// process when a previous broker instance has durably exhausted its budget.
var ErrRecoveryBudgetBlocked = errors.New("proxy recovery budget is blocked")

func (g *requestFailureGate) observe(now time.Time, window time.Duration) int {
	if window <= 0 {
		window = time.Minute
	}
	if g.since.IsZero() || now.Before(g.since) || now.Sub(g.since) > window {
		g.count = 0
		g.since = now
	}
	g.count++
	return g.count
}

func (g *requestFailureGate) reset() {
	g.count = 0
	g.since = time.Time{}
}

func classifyRequestFailure(err error) requestFailureKind {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return requestFailureIgnored
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"401", "403", "unauthorized", "forbidden", "authentication failed", "permission denied"} {
		if strings.Contains(message, marker) {
			return requestFailureTarget
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) || strings.Contains(message, "connection reset") || strings.Contains(message, "broken pipe") || strings.Contains(message, "network is unreachable") || strings.Contains(message, "no route") || strings.Contains(message, "eof") {
		return requestFailureTransient
	}
	// Backend dialers can return plain errors, so unknown failures remain
	// recoverable. The active-backend probe is the final admission check.
	return requestFailureTransient
}

func optionsNow(opts Options) time.Time {
	if opts.Now != nil {
		return opts.Now()
	}
	return time.Now()
}

func probeGapDetected(now, previous time.Time, interval time.Duration) bool {
	if interval <= 0 || now.IsZero() || previous.IsZero() {
		return false
	}
	// Strip the monotonic component so a suspend interval is still visible on
	// platforms whose monotonic clock stops while the machine sleeps.
	return now.Round(0).Sub(previous.Round(0)) > 2*interval
}

func (s *Stack) HTTPProxyURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.HTTPPort)
}

// CurrentSocksPort returns the SOCKS port used by the active backend. The
// public HTTP proxy port remains stable while this value may change during a
// candidate generation switch.
func (s *Stack) CurrentSocksPort() int {
	if s == nil {
		return 0
	}
	s.socksMu.RLock()
	defer s.socksMu.RUnlock()
	return s.SocksPort
}

func (s *Stack) Fatal() <-chan error { return s.fatalCh }

func (s *Stack) setRecoveryStateNow(state string, err error) {
	if s != nil && s.setRecoveryState != nil {
		s.setRecoveryState(state, err)
	}
}

// NotifyNetworkResume asks the stack to re-establish the tunnel. Calls are
// coalesced so a burst of resume/network notifications schedules one recovery
// attempt rather than one process restart per notification.
func (s *Stack) NotifyNetworkResume() {
	if s == nil || s.probeCh == nil || s.stopped() {
		return
	}
	select {
	case s.probeCh <- struct{}{}:
	default:
	}
}

func (s *Stack) Close(ctx context.Context) error {
	s.setRecoveryStateNow("stopping", nil)
	s.closeMu.Lock()
	if s.closeDone == nil {
		s.closeDone = make(chan struct{})
	}
	if s.closing {
		done := s.closeDone
		s.closeMu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
		s.closeMu.Lock()
		err := s.closeErr
		s.closeMu.Unlock()
		return err
	}
	s.closing = true
	done := s.closeDone
	s.closeMu.Unlock()

	err := s.closeResources(ctx)
	s.closeMu.Lock()
	s.closeErr = err
	close(done)
	s.closeMu.Unlock()
	return err
}

func (s *Stack) closeResources(ctx context.Context) error {
	if s.stopCh != nil {
		close(s.stopCh)
	}
	s.cancelRecovery()
	var err error
	if s.hostObserver != nil {
		err = s.hostObserver.Close()
	}
	if s.closeHook != nil {
		defer s.closeHook()
	}
	err = errors.Join(err, s.closeTunnels())
	if s.proxy != nil {
		err = errors.Join(err, s.proxy.Close(ctx))
	}
	if s.router != nil {
		err = errors.Join(err, s.router.Close(ctx))
	}
	return err
}

func (s *Stack) closeTunnels() error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	candidate, active := s.currentCandidate(), s.currentTunnel()
	const grace = 2 * time.Second
	var err error
	if candidate != nil && candidate != active {
		err = candidate.Stop(grace)
	}
	if active != nil {
		err = errors.Join(err, active.Stop(grace))
	}
	return err
}

func (s *Stack) currentTunnel() tunnelProcess {
	s.tunnelMu.Lock()
	defer s.tunnelMu.Unlock()
	return s.tunnel
}

func (s *Stack) isClosing() bool {
	if s == nil {
		return true
	}
	s.closeMu.Lock()
	defer s.closeMu.Unlock()
	return s.closing
}

func (s *Stack) setTunnel(tun tunnelProcess) {
	s.tunnelMu.Lock()
	s.tunnel = tun
	s.tunnelMu.Unlock()
}

func (s *Stack) setCandidate(tun tunnelProcess) {
	if s == nil {
		return
	}
	s.recoveryMu.Lock()
	s.candidate = tun
	s.recoveryMu.Unlock()
	s.publishHostState(time.Time{}, time.Time{})
}

func (s *Stack) clearCandidate(tun tunnelProcess) {
	if s == nil {
		return
	}
	s.recoveryMu.Lock()
	if s.candidate == tun {
		s.candidate = nil
	}
	s.recoveryMu.Unlock()
	s.publishHostState(time.Time{}, time.Time{})
}

func (s *Stack) currentCandidate() tunnelProcess {
	if s == nil {
		return nil
	}
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return s.candidate
}

func (s *Stack) setRecoveryCancel(cancel context.CancelFunc) {
	if s == nil {
		return
	}
	s.recoveryMu.Lock()
	s.recoveryCancel = cancel
	s.recoveryMu.Unlock()
}

func (s *Stack) clearRecoveryCancel(cancel context.CancelFunc) {
	if s == nil {
		return
	}
	s.recoveryMu.Lock()
	if s.recoveryCancel != nil {
		// A CancelFunc is not comparable. Clearing the current operation is safe
		// because the monitor owns recovery serialization; Close can still call
		// the function while this operation is unwinding.
		s.recoveryCancel = nil
	}
	s.recoveryMu.Unlock()
}

func (s *Stack) cancelRecovery() {
	if s == nil {
		return
	}
	s.recoveryMu.Lock()
	cancel := s.recoveryCancel
	s.recoveryCancel = nil
	s.recoveryMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Stack) stopped() bool {
	select {
	case <-s.stopCh:
		return true
	default:
		return false
	}
}

func (s *Stack) waitStopped(delay time.Duration) bool {
	if delay <= 0 {
		return s.stopped()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-s.stopCh:
		return true
	case <-timer.C:
		return false
	}
}

func (s *Stack) reportFatal(err error) {
	if err == nil || s.stopped() {
		return
	}
	select {
	case s.fatalCh <- err:
	case <-s.stopCh:
	}
}

func pickFreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()

	_, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return 0, err
	}
	return parsePort(portStr)
}

func parsePort(s string) (int, error) {
	addr, err := net.ResolveTCPAddr("tcp", "127.0.0.1:"+s)
	if err != nil {
		return 0, err
	}
	return addr.Port, nil
}
