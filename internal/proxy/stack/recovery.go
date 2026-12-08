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
	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
)

func (s *Stack) allowRequestFailureRecovery(opts Options, attempts *[]time.Time, cause, probeErr error) bool {
	return s.allowRequestFailureRecoveryAt(opts, attempts, cause, probeErr, optionsNow(opts))
}

func (s *Stack) allowRequestFailureRecoveryAt(opts Options, attempts *[]time.Time, cause, probeErr error, now time.Time) bool {
	window := opts.RequestFailureWindow
	if window <= 0 {
		window = opts.RestartWindow
	}
	if window <= 0 {
		window = time.Minute
	}
	*attempts = recordAttempt(*attempts, now, window)
	max := opts.MaxRequestFailureRecoveries
	if max <= 0 {
		max = opts.MaxRestarts
	}
	if max <= 0 {
		max = 3
	}
	if !s.admitPersistentRecoveryBudget(requestRecovery, now, max, window, cause, probeErr) {
		return false
	}
	if len(*attempts) <= max {
		return true
	}
	err := fmt.Errorf("request failure recovery budget exceeded: cause=%v probe=%v", cause, probeErr)
	s.setRecoveryStateNow("blocked", err)
	s.reportFatal(err)
	return false
}

func (s *Stack) recoverTunnelAt(opts Options, restarts *[]time.Time, cause error, now time.Time) bool {
	if s.stopped() || s.isClosing() {
		return false
	}
	if s.hostGateRequired() && !s.hostReadyNow() {
		if err := s.waitForHostReady(opts); err != nil {
			return !s.stopped()
		}
	}
	if s.waitStopped(opts.RestartBackoff) || s.stopped() || s.isClosing() {
		return false
	}
	s.drainHostEvents()
	if s.hostGateRequired() && !s.hostReadyNow() {
		return !s.stopped()
	}
	s.setRecoveryStateNow("building-candidate", cause)
	if !s.allowTunnelRestart(opts, restarts, cause, now) {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.setRecoveryCancel(cancel)
	defer s.clearRecoveryCancel(cancel)
	if err := s.replaceTunnel(ctx, opts, s.currentRecoveryGeneration()); err != nil {
		if s.stopped() {
			return false
		}
		s.setRecoveryStateNow("degraded", err)
	}
	return !s.stopped()
}

func (s *Stack) allowTunnelRestart(opts Options, restarts *[]time.Time, cause error, now time.Time) bool {
	if opts.MaxRestarts < 0 {
		return true
	}
	window := opts.RestartWindow
	if window <= 0 {
		window = time.Minute
	}
	if !s.admitPersistentRecoveryBudget(restartRecovery, now, opts.MaxRestarts, window, cause, nil) {
		return false
	}
	*restarts = recordAttempt(*restarts, now, window)
	if len(*restarts) <= opts.MaxRestarts {
		return true
	}
	s.setRecoveryStateNow("blocked", cause)
	s.reportFatal(fmt.Errorf("ssh tunnel recovery budget exceeded: %w", cause))
	return false
}

func recordAttempt(attempts []time.Time, now time.Time, window time.Duration) []time.Time {
	cutoff := now.Add(-window)
	kept := attempts[:0]
	for _, at := range attempts {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	return append(kept, now)
}

func (s *Stack) replaceTunnel(ctx context.Context, opts Options, generation uint64) (retErr error) {
	port, err := reserveCandidatePort(s.CurrentSocksPort())
	if err != nil {
		return err
	}
	tun, err := opts.makeTunnel(s.Profile, port)
	if err != nil {
		return fmt.Errorf("create candidate tunnel: %w", err)
	}
	installed := false
	defer func() {
		s.clearCandidate(tun)
		if !installed {
			retErr = errors.Join(retErr, tun.Stop(opts.TunnelStopGrace))
		}
	}()
	if err = s.startCandidate(tun, generation); err != nil {
		return err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	if err = s.verifyCandidate(ctx, opts, tun, addr, generation); err != nil {
		return err
	}
	old := s.currentTunnel()
	oldGeneration, err := s.installCandidate(tun, addr, port, generation)
	if err != nil {
		return err
	}
	installed = true
	cleanupErr := s.retireTunnel(ctx, opts.TunnelStopGrace, old, oldGeneration)
	s.setRecoveryStateNow("ready", cleanupErr)
	return nil
}

func reserveCandidatePort(activePort int) (int, error) {
	port, hold, err := reservePort()
	if err != nil {
		return 0, fmt.Errorf("reserve candidate SOCKS port: %w", err)
	}
	if port == activePort {
		// Keep the first reservation until a distinct port has been reserved.
		other, distinct, reserveErr := reservePort()
		if reserveErr != nil {
			return 0, errors.Join(fmt.Errorf("reserve distinct candidate SOCKS port: %w", reserveErr), hold.Close())
		}
		return other, errors.Join(hold.Close(), distinct.Close())
	}
	return port, hold.Close()
}

func (s *Stack) startCandidate(tun tunnelProcess, generation uint64) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.stopped() || s.isClosing() {
		return context.Canceled
	}
	if !s.recoveryGenerationCurrent(generation) {
		return errors.New("host state changed before candidate start")
	}
	s.setCandidate(tun)
	if err := tun.Start(); err != nil {
		return fmt.Errorf("start candidate tunnel: %w", err)
	}
	return nil
}

func (s *Stack) verifyCandidate(ctx context.Context, opts Options, tun tunnelProcess, addr string, generation uint64) error {
	if err := waitForTCPTunnelContext(ctx, addr, opts.SocksReadyTimeout, tun); err != nil {
		return fmt.Errorf("candidate TCP readiness: %w", err)
	}
	if err := waitForSOCKS5Context(ctx, addr, opts.SocksReadyTimeout, tun); err != nil {
		return fmt.Errorf("candidate SOCKS5 readiness: %w", err)
	}
	if !s.recoveryGenerationCurrent(generation) {
		return errors.New("host state changed during candidate readiness")
	}
	if opts.RouteProbe != nil {
		if host, port, ok := routeTarget(s.Profile, opts); ok {
			if err := s.probeTarget(ctx, opts, addr, host, port); err != nil {
				return fmt.Errorf("candidate route capability probe: %w", err)
			}
		}
	}
	return nil
}

func (s *Stack) probeTarget(ctx context.Context, opts Options, addr, host string, port int) error {
	timeout := minProbeTimeout(opts.SocksReadyTimeout)
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := opts.RouteProbe(probeCtx, addr, host, port, timeout)
	if s.recordRouteEvidence != nil {
		s.recordRouteEvidence(net.JoinHostPort(host, strconv.Itoa(port)), err)
	}
	return err
}

func (s *Stack) installCandidate(tun tunnelProcess, addr string, port int, generation uint64) (uint64, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.stopped() || s.isClosing() {
		return 0, context.Canceled
	}
	if !s.recoveryGenerationCurrent(generation) {
		return 0, errors.New("host state changed before generation switch")
	}
	var oldGeneration uint64
	if s.router != nil {
		dialer, err := localproxy.NewSOCKS5Dialer(addr, 10*time.Second)
		if err != nil {
			return 0, fmt.Errorf("create candidate dialer: %w", err)
		}
		s.setRecoveryStateNow("switching", nil)
		oldGeneration, err = s.router.Swap(dialer)
		if err != nil {
			return 0, fmt.Errorf("switch proxy generation: %w", err)
		}
	}
	if s.setProxySocksAddr != nil {
		s.setProxySocksAddr(addr)
	}
	s.socksMu.Lock()
	s.SocksPort = port
	s.socksMu.Unlock()
	s.setTunnel(tun)
	return oldGeneration, nil
}

func (s *Stack) retireTunnel(ctx context.Context, grace time.Duration, tun tunnelProcess, generation uint64) error {
	var err error
	if generation != 0 && s.router != nil {
		drainCtx, cancel := context.WithTimeout(ctx, grace)
		err = s.router.Drain(drainCtx, generation)
		cancel()
	}
	if tun != nil {
		err = errors.Join(err, tun.Stop(grace))
	}
	return err
}

type recoveryKind string

const (
	restartRecovery recoveryKind = "restart"
	requestRecovery recoveryKind = "request"
)

func routeTarget(profile config.Profile, opts Options) (string, int, bool) {
	host := strings.TrimSpace(opts.RouteTargetHost)
	if host == "" {
		host = strings.TrimSpace(profile.RouteTargetHost)
	}
	port := opts.RouteTargetPort
	if port <= 0 {
		port = profile.RouteTargetPort
	}
	if host == "" || port <= 0 || port > 65535 {
		return "", 0, false
	}
	return host, port, true
}

// admitPersistentRecoveryBudget is the cross-process circuit breaker. It is
// intentionally independent from the monitor's local slice: a child daemon
// restart must not reset the number of recovery attempts that a supervisor
// sees. A persistence failure is fail-closed because otherwise the next
// process could restart indefinitely with no durable accounting.
func (s *Stack) admitPersistentRecoveryBudget(kind recoveryKind, now time.Time, max int, window time.Duration, cause, probeErr error) bool {
	if s == nil || max < 0 {
		return true
	}
	if window <= 0 {
		window = time.Minute
	}

	s.budgetMu.Lock()
	budget := s.recoveryBudget
	var start *time.Time
	var attempts *int
	switch kind {
	case requestRecovery:
		start = &budget.RequestWindowStartedAt
		attempts = &budget.RequestAttempts
	default:
		start = &budget.RestartWindowStartedAt
		attempts = &budget.RestartAttempts
	}
	if start.IsZero() || now.Before(*start) || now.Sub(*start) > window {
		*start = now
		*attempts = 0
	}
	(*attempts)++
	if *attempts > max {
		budget.Blocked = true
		budget.BlockedAt = now
		reason := fmt.Sprintf("%s recovery budget exceeded: cause=%v probe=%v", kind, cause, probeErr)
		if kind == requestRecovery {
			reason = fmt.Sprintf("request failure recovery budget exceeded: cause=%v probe=%v", cause, probeErr)
		}
		budget.LastReason = reason
	}
	s.recoveryBudget = budget
	persist := s.persistRecoveryBudget
	s.budgetMu.Unlock()

	if persist != nil {
		if err := persist(budget); err != nil {
			budget.Blocked = true
			budget.BlockedAt = now
			budget.LastReason = fmt.Sprintf("persist recovery budget: %v", err)
			s.budgetMu.Lock()
			s.recoveryBudget = budget
			s.budgetMu.Unlock()
		}
	}
	if !budget.Blocked {
		return true
	}
	err := fmt.Errorf("%w: %s", ErrRecoveryBudgetBlocked, budget.LastReason)
	s.setRecoveryStateNow("blocked", err)
	s.reportFatal(err)
	return false
}
