package stack

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/hoststate"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/ssh"
)

func (s *Stack) publishHostState(eventAt, probeAt time.Time) {
	if s == nil {
		return
	}
	s.hostMu.RLock()
	power := s.powerState
	network := s.networkState
	ready := s.hostReady
	probeCount := s.hostProbeCount
	generation := s.recoveryGen
	s.hostMu.RUnlock()
	candidate := s.currentCandidate() != nil
	if s.setHostState != nil {
		s.setHostState(power, network, ready, eventAt, probeAt, probeCount, generation, candidate)
	}
}

func (s *Stack) hostGateRequired() bool {
	return s != nil && s.hostObserver != nil && s.hostProbe != nil
}

func (s *Stack) hostSuspended() bool {
	if s == nil {
		return false
	}
	s.hostMu.RLock()
	defer s.hostMu.RUnlock()
	return s.powerState == hoststate.PowerSuspended
}

func (s *Stack) hostReadyNow() bool {
	if s == nil || !s.hostGateRequired() {
		return true
	}
	s.hostMu.RLock()
	defer s.hostMu.RUnlock()
	return s.hostReady && s.powerState != hoststate.PowerSuspended
}

func (s *Stack) currentRecoveryGeneration() uint64 {
	if s == nil {
		return 0
	}
	s.hostMu.RLock()
	defer s.hostMu.RUnlock()
	return s.recoveryGen
}

func (s *Stack) recoveryGenerationCurrent(generation uint64) bool {
	if s == nil || s.stopped() {
		return false
	}
	s.drainHostEvents()
	if s.hostGateRequired() && !s.hostReadyNow() {
		return false
	}
	return s.currentRecoveryGeneration() == generation
}

func (s *Stack) handleHostEvent(event hoststate.Event) bool {
	if s == nil {
		return false
	}
	if event.At.IsZero() {
		event.At = time.Now()
	}
	s.hostMu.Lock()
	s.lastHostEventAt = event.At
	s.recoveryGen++
	switch event.Kind {
	case hoststate.EventPowerWillSleep:
		s.powerState = hoststate.PowerSuspended
		s.networkState = hoststate.NetworkUnknown
		s.hostReady = false
	case hoststate.EventPowerDidWake:
		s.powerState = hoststate.PowerWaking
		s.networkState = hoststate.NetworkUnknown
		s.hostReady = false
	case hoststate.EventNetworkChanged, hoststate.EventObserverError:
		if s.powerState != hoststate.PowerSuspended {
			s.powerState = hoststate.PowerAwake
		}
		s.networkState = hoststate.NetworkUnknown
		s.hostReady = false
	default:
		s.networkState = hoststate.NetworkUnknown
		s.hostReady = false
	}
	s.hostMu.Unlock()
	s.publishHostState(event.At, time.Time{})

	switch event.Kind {
	case hoststate.EventPowerWillSleep:
		s.setRecoveryStateNow("suspended", nil)
		return false
	case hoststate.EventPowerDidWake, hoststate.EventNetworkChanged, hoststate.EventObserverError:
		s.setRecoveryStateNow("waiting-for-network", nil)
		return true
	default:
		return false
	}
}

func (s *Stack) recordHostProbe(probeAt time.Time, err error) {
	s.hostMu.Lock()
	s.hostProbeAt = probeAt
	s.hostProbeCount++
	if err == nil {
		s.powerState = hoststate.PowerAwake
		s.networkState = hoststate.NetworkReady
		s.hostReady = true
	} else if s.powerState != hoststate.PowerSuspended {
		s.networkState = hoststate.NetworkDown
		s.hostReady = false
	}
	s.hostMu.Unlock()
	s.publishHostState(time.Time{}, probeAt)
}

func (s *Stack) waitForHostReady(opts Options) error {
	if s == nil || !s.hostGateRequired() {
		return nil
	}
	if opts.HostProbeTimeout <= 0 {
		opts.HostProbeTimeout = minProbeTimeout(opts.SocksReadyTimeout)
	}
	delays := []time.Duration{
		250 * time.Millisecond,
		500 * time.Millisecond,
		1 * time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		15 * time.Second,
		30 * time.Second,
	}
	for attempt := 0; ; attempt++ {
		if s.stopped() {
			return context.Canceled
		}
		if s.hostSuspended() {
			if err := s.waitForHostResume(); err != nil {
				return err
			}
			continue
		}
		probeAt := optionsNow(opts)
		ctx, cancel := context.WithTimeout(context.Background(), minProbeTimeout(opts.HostProbeTimeout))
		err := s.hostProbe(ctx)
		cancel()
		s.recordHostProbe(probeAt, err)
		if err == nil {
			s.setRecoveryStateNow("revalidating-after-wake", nil)
			return nil
		}
		s.setRecoveryStateNow("waiting-for-network", err)
		delay := delays[len(delays)-1]
		if attempt < len(delays) {
			delay = delays[attempt]
		}
		if err := s.awaitHostRetry(delay); err != nil {
			return err
		}
	}
}

func (s *Stack) awaitHostRetry(delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-s.stopCh:
		return context.Canceled
	case event, ok := <-s.hostEvents:
		if !ok {
			s.hostEvents = nil
			return nil
		}
		s.handleHostEvent(event)
		s.drainHostEvents()
	case <-timer.C:
	}
	return nil
}

// waitForHostResume blocks while the host is suspended. In particular, it
// must not return to monitor's select loop while a dead tunnel's Done channel
// is already closed, otherwise that channel stays permanently ready and the
// monitor can spin at full CPU until a wake event arrives.
func (s *Stack) waitForHostResume() error {
	if s == nil || !s.hostGateRequired() {
		return nil
	}
	for {
		if s.stopped() {
			return context.Canceled
		}
		if !s.hostSuspended() {
			return nil
		}
		events := s.hostEvents
		if events == nil {
			select {
			case <-s.stopCh:
				return context.Canceled
			}
		}
		select {
		case <-s.stopCh:
			return context.Canceled
		case event, ok := <-events:
			if !ok {
				s.hostEvents = nil
				continue
			}
			s.handleHostEvent(event)
			s.drainHostEvents()
		}
	}
}

func hostProbeTarget(profile config.Profile) (host string, port int, direct bool) {
	host, port, direct, _ = resolveHostProbeTargetContext(context.Background(), profile)
	return host, port, direct
}

func resolveHostProbeTargetContext(ctx context.Context, profile config.Profile) (host string, port int, direct bool, err error) {
	return resolveHostProbeTargetContextWith(ctx, profile, defaultHostProbeDependencies())
}

// hostProbeDependencies keeps the production admission path deterministic in
// tests without weakening the real checks. In particular, tests can model a
// wake window in which interfaces are already UP while the SSH endpoint still
// fails DNS/TCP, instead of replacing the entire host probe with an idealized
// callback.
type hostProbeDependencies struct {
	listInterfaces  func() ([]net.Interface, error)
	resolveEndpoint func(context.Context, string, []string) (ssh.EffectiveEndpoint, error)
	dialContext     func(context.Context, string, string) (net.Conn, error)
}

func defaultHostProbeDependencies() hostProbeDependencies {
	return hostProbeDependencies{
		listInterfaces:  net.Interfaces,
		resolveEndpoint: ssh.ResolveEffectiveEndpoint,
		dialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}
}

func resolveHostProbeTargetContextWith(ctx context.Context, profile config.Profile, deps hostProbeDependencies) (host string, port int, direct bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if deps.resolveEndpoint == nil {
		deps.resolveEndpoint = ssh.ResolveEffectiveEndpoint
	}
	if ssh.ArgsUseConfigFile(profile.SSHArgs) {
		return resolveSSHConfigEndpoint(ctx, profile, deps.resolveEndpoint)
	}
	if ssh.ArgsUseProxyRoute(profile.SSHArgs) {
		// The final destination may only be reachable through the SSH jump
		// route. The local interface gate remains useful; the candidate SSH
		// connection is the authoritative endpoint probe.
		return "", 0, false, nil
	}
	return profile.Host, profile.Port, true, nil
}

// The capability target is checked through SOCKS. The local wake probe may
// connect only to the SSH endpoint or its first jump host.
func resolveSSHConfigEndpoint(ctx context.Context, profile config.Profile, resolve func(context.Context, string, []string) (ssh.EffectiveEndpoint, error)) (string, int, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	effective, err := resolve(ctx, profile.Host, profile.SSHArgs)
	if err != nil {
		return "", 0, false, err
	}
	if host, port, ok := ssh.FirstProxyHop(effective.ProxyJump); ok {
		return host, port, true, nil
	}
	if cmd := strings.TrimSpace(effective.ProxyCommand); cmd != "" && !strings.EqualFold(cmd, "none") {
		return "", 0, false, nil
	}
	return effective.Host, effective.Port, true, nil
}

func probeHostNetwork(ctx context.Context, profile config.Profile) error {
	return probeHostNetworkWith(ctx, profile, defaultHostProbeDependencies())
}

func probeHostNetworkWith(ctx context.Context, profile config.Profile, deps hostProbeDependencies) error {
	if deps.listInterfaces == nil {
		deps.listInterfaces = net.Interfaces
	}
	if deps.dialContext == nil {
		deps.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}
	}
	interfaces, err := deps.listInterfaces()
	if err != nil {
		return fmt.Errorf("list network interfaces: %w", err)
	}
	hasUsableInterface := false
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp != 0 && iface.Flags&net.FlagLoopback == 0 {
			hasUsableInterface = true
			break
		}
	}
	if !hasUsableInterface {
		return errors.New("no usable network interface")
	}
	host, port, direct, resolveErr := resolveHostProbeTargetContextWith(ctx, profile, deps)
	if resolveErr != nil {
		return fmt.Errorf("resolve SSH endpoint: %w", resolveErr)
	}
	if !direct {
		return nil
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := deps.dialContext(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("ssh endpoint %s unavailable: %w", address, err)
	}
	_ = conn.Close()
	return nil
}

// ProbeHostNetwork checks local reachability before a supervisor starts SSH.
func ProbeHostNetwork(ctx context.Context, profile config.Profile) error {
	return probeHostNetwork(ctx, profile)
}
