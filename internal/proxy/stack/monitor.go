package stack

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/hoststate"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
)

type recoveryMonitor struct {
	stack     *Stack
	opts      Options
	lastProbe time.Time
	restarts  []time.Time
	failures  []time.Time
	gate      requestFailureGate
}

func (s *Stack) monitor(opts Options) {
	if opts.ProbeInterval <= 0 {
		opts.ProbeInterval = 5 * time.Second
	}
	if opts.RestartWindow <= 0 {
		opts.RestartWindow = time.Minute
	}
	if opts.RequestFailureWindow <= 0 {
		opts.RequestFailureWindow = opts.RestartWindow
	}
	if opts.RequestFailureAdmissionWindow <= 0 {
		opts.RequestFailureAdmissionWindow = opts.RequestFailureWindow
	}
	if opts.RequestFailureConfirmations <= 0 {
		opts.RequestFailureConfirmations = 2
	}
	m := recoveryMonitor{stack: s, opts: opts, lastProbe: optionsNow(opts)}
	ticker := time.NewTicker(opts.ProbeInterval)
	defer ticker.Stop()
	for m.step(ticker.C) {
	}
}

func (m *recoveryMonitor) step(tick <-chan time.Time) bool {
	s := m.stack
	tun := s.currentTunnel()
	if tun == nil {
		s.reportFatal(errors.New("ssh tunnel missing"))
		return false
	}
	select {
	case <-s.stopCh:
		return false
	case event, ok := <-s.hostEvents:
		if !ok {
			s.hostEvents = nil
			return true
		}
		return m.hostEvent(event)
	case <-tun.Done():
		return m.tunnelExited(tun)
	case <-s.probeCh:
		return m.networkResumed()
	case err := <-s.failureCh:
		return m.requestFailed(err)
	case <-tick:
		return m.periodicProbe()
	}
}

func (m *recoveryMonitor) hostEvent(event hoststate.Event) bool {
	s := m.stack
	if !s.handleHostEvent(event) {
		return true
	}
	s.drainHostEvents()
	if s.hostSuspended() {
		return true
	}
	if err := s.waitForHostReady(m.opts); err != nil {
		return !s.stopped()
	}
	return m.probeAndRecover(probeRoute, "host event probe failed")
}

func (m *recoveryMonitor) tunnelExited(tun tunnelProcess) bool {
	s := m.stack
	s.drainHostEvents()
	resumed := m.detectResume("tunnel-exit-gap")
	if s.hostGateRequired() && (resumed || !s.hostReadyNow()) {
		if err := s.waitForHostReady(m.opts); err != nil {
			return !s.stopped()
		}
	}
	err := tun.Wait()
	if err == nil {
		err = errors.New("ssh tunnel exited")
	}
	if !m.recover(err) {
		return false
	}
	s.drainProbeSignals()
	m.lastProbe = optionsNow(m.opts)
	return true
}

func (m *recoveryMonitor) networkResumed() bool {
	s := m.stack
	if s.stopped() {
		return false
	}
	if s.hostGateRequired() {
		s.handleHostEvent(hoststate.Event{Kind: hoststate.EventNetworkChanged, Source: "resume-signal"})
		if err := s.waitForHostReady(m.opts); err != nil {
			return !s.stopped()
		}
	}
	if !m.probeAndRecover(probeRoute, "network resume probe failed") {
		return false
	}
	s.drainProbeSignals()
	return true
}

func (m *recoveryMonitor) requestFailed(cause error) bool {
	s := m.stack
	if s.stopped() {
		return false
	}
	if classifyRequestFailure(cause) != requestFailureTransient {
		m.gate.reset()
		s.drainFailureSignals()
		return true
	}
	if err := s.waitForHostReady(m.opts); err != nil {
		s.drainFailureSignals()
		return !s.stopped()
	}
	m.gate.observe(optionsNow(m.opts), m.opts.RequestFailureAdmissionWindow)
	if err := s.probeTunnel(m.opts, probeRoute); err != nil {
		if !m.recoverRequestFailure(cause, err) {
			return false
		}
	} else {
		m.gate.reset()
		m.failures = m.failures[:0]
	}
	s.drainProbeSignals()
	s.drainFailureSignals()
	m.lastProbe = optionsNow(m.opts)
	return true
}

func (m *recoveryMonitor) recoverRequestFailure(cause, probeErr error) bool {
	s := m.stack
	now := optionsNow(m.opts)
	if m.gate.observe(now, m.opts.RequestFailureAdmissionWindow) < m.opts.RequestFailureConfirmations {
		s.setRecoveryStateNow("degraded", fmt.Errorf("request failure confirmation pending: %w", probeErr))
		return true
	}
	if !s.allowRequestFailureRecoveryAt(m.opts, &m.failures, cause, probeErr, now) {
		return false
	}
	if !m.recover(fmt.Errorf("request failure probe failed: %w", probeErr)) {
		return false
	}
	m.gate.reset()
	return true
}

func (m *recoveryMonitor) periodicProbe() bool {
	s := m.stack
	mode := probeSOCKS
	if m.detectResume("probe-gap") {
		mode = probeRoute
	}
	m.lastProbe = optionsNow(m.opts)
	if s.hostGateRequired() && !s.hostReadyNow() {
		if err := s.waitForHostReady(m.opts); err != nil {
			return !s.stopped()
		}
	}
	if err := s.probeTunnel(m.opts, mode); err != nil {
		if !m.recover(fmt.Errorf("periodic proxy probe failed: %w", err)) {
			return false
		}
		m.lastProbe = optionsNow(m.opts)
		s.drainProbeSignals()
	}
	return true
}

func (m *recoveryMonitor) detectResume(source string) bool {
	now := optionsNow(m.opts)
	resumed := probeGapDetected(now, m.lastProbe, m.opts.ProbeInterval)
	if resumed && m.stack.hostGateRequired() {
		m.stack.handleHostEvent(hoststate.Event{Kind: hoststate.EventPowerDidWake, At: now, Source: source})
	}
	return resumed
}

func (m *recoveryMonitor) probeAndRecover(mode probeMode, reason string) bool {
	if err := m.stack.probeTunnel(m.opts, mode); err != nil {
		if !m.recover(fmt.Errorf("%s: %w", reason, err)) {
			return false
		}
	}
	m.lastProbe = optionsNow(m.opts)
	return true
}

func (m *recoveryMonitor) recover(cause error) bool {
	return m.stack.recoverTunnelAt(m.opts, &m.restarts, cause, optionsNow(m.opts))
}

type probeMode uint8

const (
	probeSOCKS probeMode = iota
	probeRoute
)

func (s *Stack) probeTunnel(opts Options, mode probeMode) error {
	s.setRecoveryStateNow("probing", nil)
	tun := s.currentTunnel()
	if tun == nil {
		return s.probeResult(errors.New("ssh tunnel missing"))
	}
	select {
	case <-tun.Done():
		return s.probeResult(fmt.Errorf("ssh tunnel exited: %w", tun.Wait()))
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), minProbeTimeout(opts.SocksReadyTimeout))
	defer cancel()
	socksAddr := fmt.Sprintf("127.0.0.1:%d", s.CurrentSocksPort())
	if mode == probeRoute && opts.RouteProbe != nil {
		if targetHost, targetPort, ok := routeTarget(s.Profile, opts); ok {
			return s.probeResult(s.probeTarget(ctx, opts, socksAddr, targetHost, targetPort))
		}
	}
	return s.probeResult(localproxy.ProbeSOCKS5(ctx, socksAddr, minProbeTimeout(opts.SocksReadyTimeout)))
}

func (s *Stack) probeResult(err error) error {
	if err != nil {
		s.setRecoveryStateNow("degraded", err)
	} else {
		s.setRecoveryStateNow("ready", nil)
	}
	return err
}

func minProbeTimeout(timeout time.Duration) time.Duration {
	const maxProbeTimeout = 750 * time.Millisecond
	if timeout <= 0 || timeout > maxProbeTimeout {
		return maxProbeTimeout
	}
	return timeout
}

func (s *Stack) drainProbeSignals() {
	select {
	case <-s.probeCh:
	default:
	}
}
func (s *Stack) drainHostEvents() {
	if s == nil || s.hostEvents == nil {
		return
	}
	const maxHostEventsPerDrain = 64
	for range maxHostEventsPerDrain {
		select {
		case event, ok := <-s.hostEvents:
			if !ok {
				s.hostEvents = nil
				return
			}
			s.handleHostEvent(event)
		default:
			return
		}
	}
}

func (s *Stack) drainFailureSignals() {
	select {
	case <-s.failureCh:
	default:
	}
}
