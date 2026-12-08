package stack

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/hoststate"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
)

// reservePort allocates a TCP port on the loopback interface and returns the
// port number together with the held listener. The caller must close the
// listener to release the port (typically right before handing it to SSH).
func reservePort() (int, net.Listener, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, nil, err
	}
	return ln.Addr().(*net.TCPAddr).Port, ln, nil
}

func Start(profile config.Profile, instanceID string, opts Options) (*Stack, error) {
	return StartContext(context.Background(), profile, instanceID, opts)
}

// StartContext bounds startup only. After success, the caller owns the stack
// and must Close it independently of the startup context.
func StartContext(ctx context.Context, profile config.Profile, instanceID string, opts Options) (*Stack, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateProfile(profile, instanceID, opts.RecoveryBudget); err != nil {
		return nil, err
	}
	opts = startDefaults(profile, opts)
	const maxPortRetries = 3
	for attempt := 0; ; attempt++ {
		s, err := startProxyAttempt(ctx, profile, instanceID, opts)
		if err == nil {
			return activateStack(ctx, s, opts)
		}
		if opts.SocksPort != 0 || !errors.Is(err, errSocksBind) || ctx.Err() != nil || attempt == maxPortRetries {
			return nil, err
		}
	}
}

func validateProfile(profile config.Profile, instanceID string, budget config.ProxyRecoveryBudget) error {
	if profile.Host == "" {
		return errors.New("profile host is required")
	}
	if profile.Port <= 0 {
		return errors.New("profile port is required")
	}
	if profile.User == "" {
		return errors.New("profile user is required")
	}
	if instanceID == "" {
		return errors.New("instance id is required")
	}
	if budget.Blocked {
		return fmt.Errorf("%w: %s", ErrRecoveryBudgetBlocked, budget.LastReason)
	}
	return nil
}

func startDefaults(profile config.Profile, opts Options) Options {
	if opts.HTTPListenAddr == "" {
		opts.HTTPListenAddr = "127.0.0.1:0"
	}
	opts = recoveryDefaults(opts)
	if opts.SocksReadyTimeout <= 0 {
		opts.SocksReadyTimeout = 30 * time.Second
	}
	if opts.ProbeInterval <= 0 {
		opts.ProbeInterval = 5 * time.Second
	}
	if opts.HostProbeTimeout <= 0 {
		opts.HostProbeTimeout = minProbeTimeout(opts.SocksReadyTimeout)
	}
	if opts.RouteProbe == nil {
		opts.RouteProbe = localproxy.ProbeSOCKS5Target
	}
	if opts.HostObserver == nil {
		opts.HostObserver = hoststate.NewDefaultObserver(hoststate.Options{Interval: opts.ProbeInterval})
	}
	if opts.HostProbe == nil {
		opts.HostProbe = func(ctx context.Context) error {
			return probeHostNetwork(ctx, profile)
		}
	}
	return opts
}

func recoveryDefaults(opts Options) Options {
	if opts.MaxRestarts <= 0 {
		opts.MaxRestarts = 3
	}
	if opts.RestartBackoff <= 0 {
		opts.RestartBackoff = 1 * time.Second
	}
	if opts.TunnelStopGrace <= 0 {
		opts.TunnelStopGrace = 2 * time.Second
	}
	if opts.RestartWindow <= 0 {
		opts.RestartWindow = time.Minute
	}
	if opts.MaxRequestFailureRecoveries <= 0 {
		opts.MaxRequestFailureRecoveries = opts.MaxRestarts
	}
	if opts.RequestFailureWindow <= 0 {
		opts.RequestFailureWindow = opts.RestartWindow
	}
	if opts.RequestFailureConfirmations <= 0 {
		opts.RequestFailureConfirmations = 2
	}
	if opts.RequestFailureAdmissionWindow <= 0 {
		opts.RequestFailureAdmissionWindow = opts.RequestFailureWindow
	}
	return opts
}

var errSocksBind = errors.New("SSH dynamic forwarding did not bind")

func startProxyAttempt(ctx context.Context, profile config.Profile, instanceID string, opts Options) (*Stack, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	socksPort, reservation, err := reserveSOCKSPort(opts.SocksPort)
	if err != nil {
		return nil, err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", socksPort)
	ps, err := setupHTTPProxyWithOptions(addr, instanceID, opts)
	if err != nil {
		return nil, errors.Join(err, reservation.Close())
	}
	if err = reservation.Close(); err != nil {
		return nil, errors.Join(err, closeProxySetup(ps))
	}
	tun, err := startTunnel(ctx, profile, socksPort, opts)
	if err != nil {
		return nil, errors.Join(err, closeProxySetup(ps))
	}
	s := &Stack{
		InstanceID:            instanceID,
		Profile:               profile,
		SocksPort:             socksPort,
		HTTPAddr:              ps.httpAddr,
		HTTPPort:              ps.httpPort,
		proxy:                 ps.proxy,
		tunnel:                tun,
		fatalCh:               make(chan error, 1),
		stopCh:                make(chan struct{}),
		probeCh:               ps.probeCh,
		failureCh:             ps.failureCh,
		router:                ps.router,
		setProxySocksAddr:     ps.setSocksAddr,
		setRecoveryState:      ps.setRecoveryState,
		recordRouteEvidence:   ps.recordRouteEvidence,
		setHostState:          ps.setHostState,
		hostObserver:          opts.HostObserver,
		hostProbe:             opts.HostProbe,
		powerState:            hoststate.PowerAwake,
		networkState:          hoststate.NetworkReady,
		hostReady:             true,
		recoveryBudget:        opts.RecoveryBudget,
		persistRecoveryBudget: opts.PersistRecoveryBudget,
	}
	return s, nil
}

func activateStack(ctx context.Context, s *Stack, opts Options) (*Stack, error) {
	s.hostEvents = opts.HostObserver.Events()
	if err := opts.HostObserver.Start(); err != nil {
		return nil, errors.Join(fmt.Errorf("start host state observer: %w", err), s.Close(context.Background()))
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, s.Close(context.Background()))
	}
	s.publishHostState(time.Time{}, time.Time{})
	s.setRecoveryStateNow("ready", nil)
	go s.monitor(opts)
	return s, nil
}

func reserveSOCKSPort(port int) (int, net.Listener, error) {
	if port == 0 {
		return reservePort()
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return 0, nil, fmt.Errorf("reserve requested socks port %d: %w", port, err)
	}
	return port, ln, nil
}

func startTunnel(ctx context.Context, profile config.Profile, port int, opts Options) (tunnelProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tun, err := opts.makeTunnel(profile, port)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := tun.Start(); err != nil {
		return nil, err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	if err = waitForTCPTunnelContext(ctx, addr, opts.SocksReadyTimeout, tun); err != nil {
		return nil, errors.Join(fmt.Errorf("%w: %w", errSocksBind, err), tun.Stop(opts.TunnelStopGrace))
	}
	if err = waitForSOCKS5Context(ctx, addr, opts.SocksReadyTimeout, tun); err != nil {
		return nil, errors.Join(err, tun.Stop(opts.TunnelStopGrace))
	}
	return tun, nil
}
