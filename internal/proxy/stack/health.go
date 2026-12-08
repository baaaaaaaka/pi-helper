package stack

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/hoststate"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
)

const (
	routeEvidenceTTL = 30 * time.Second
	maxRouteEvidence = 256
)

func (h *proxyHealthState) currentTime() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

func (h *proxyHealthState) set(state string, err error) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.recovery = state
	if state == "probing" || state == "ready" || err != nil {
		h.lastProbeAt = h.currentTime()
	}
	if state == "probing" {
		h.probeCount++
	}
	if state == "building-candidate" {
		h.recoveryCount++
	}
	if err != nil {
		h.lastProbeError = err.Error()
		h.lastRecovery = err.Error()
	} else if state == "ready" {
		h.lastProbeError = ""
	}
	h.mu.Unlock()
}

func (h *proxyHealthState) setHostState(power hoststate.PowerState, network hoststate.NetworkState, ready bool, eventAt, probeAt time.Time, probeCount, generation uint64, candidate bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.powerState = power
	h.networkState = network
	h.hostReady = ready
	if !eventAt.IsZero() {
		h.lastHostEventAt = eventAt
	}
	if !probeAt.IsZero() {
		h.hostProbeAt = probeAt
	}
	h.hostProbeCount = probeCount
	h.recoveryGen = generation
	h.candidateActive = candidate
	h.mu.Unlock()
}

func (h *proxyHealthState) recordBackendFailure() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.backendFailures++
	h.mu.Unlock()
}

func (h *proxyHealthState) recordRouteEvidence(target string, err error) {
	if h == nil || target == "" {
		return
	}
	now := h.currentTime()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.routeEvidence == nil {
		h.routeEvidence = make(map[string]localproxy.RouteEvidence)
	}
	evidence, exists := h.routeEvidence[target]
	if !exists && len(h.routeEvidence) == maxRouteEvidence {
		h.removeOldestRouteEvidence()
	}
	evidence.Target = target
	if err == nil {
		evidence.Ready = true
		evidence.LastSuccessAt = now
		evidence.LastError = ""
		evidence.ExpiresAt = now.Add(routeEvidenceTTL)
	} else {
		evidence.Ready = false
		evidence.LastFailureAt = now
		evidence.LastError = err.Error()
		evidence.ExpiresAt = time.Time{}
	}
	h.routeEvidence[target] = evidence
}

func (h *proxyHealthState) snapshot() localproxy.HealthStatus {
	if h == nil {
		return localproxy.HealthStatus{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	evidence := make(map[string]localproxy.RouteEvidence, len(h.routeEvidence))
	capabilityReady := false
	now := h.currentTime()
	for target, item := range h.routeEvidence {
		evidence[target] = item
		if item.Ready && item.ExpiresAt.After(now) {
			capabilityReady = true
		}
	}
	return localproxy.HealthStatus{
		RouteEvidence:        evidence,
		CapabilityRouteReady: capabilityReady,
		Recovery:             h.recovery,
		LastProbeAt:          h.lastProbeAt,
		LastProbeError:       h.lastProbeError,
		ProbeCount:           h.probeCount,
		RecoveryCount:        h.recoveryCount,
		BackendFailures:      h.backendFailures,
		PowerState:           string(h.powerState),
		HostNetworkState:     string(h.networkState),
		HostReady:            h.hostReady,
		LastHostEventAt:      h.lastHostEventAt,
		LastHostProbeAt:      h.hostProbeAt,
		HostProbeCount:       h.hostProbeCount,
		RecoveryGeneration:   h.recoveryGen,
		CandidateActive:      h.candidateActive,
		LastRecoveryCause:    h.lastRecovery,
	}
}

func (h *proxyHealthState) removeOldestRouteEvidence() {
	var oldest string
	var seen time.Time
	for host, item := range h.routeEvidence {
		last := item.LastSuccessAt
		if item.LastFailureAt.After(last) {
			last = item.LastFailureAt
		}
		if oldest == "" || last.Before(seen) {
			oldest, seen = host, last
		}
	}
	delete(h.routeEvidence, oldest)
}

// setupHTTPProxy creates a SOCKS5 dialer pointing at socksAddr, builds an
// HTTP proxy on top of it, and starts listening on httpListenAddr.
func setupHTTPProxy(socksAddr, httpListenAddr, instanceID string) (*proxySetup, error) {
	return setupHTTPProxyWithIdentity(socksAddr, httpListenAddr, instanceID, instanceID, "")
}

func setupHTTPProxyWithIdentity(socksAddr, httpListenAddr, instanceID, brokerID, brokerEpoch string) (*proxySetup, error) {
	return setupHTTPProxyWithOptions(socksAddr, instanceID, Options{
		HTTPListenAddr: httpListenAddr, BrokerID: brokerID, BrokerEpoch: brokerEpoch,
	})
}

func setupHTTPProxyWithOptions(socksAddr, instanceID string, opts Options) (*proxySetup, error) {
	dialer, err := localproxy.NewSOCKS5Dialer(socksAddr, 10*time.Second)
	if err != nil {
		return nil, err
	}
	router, err := localproxy.NewGenerationRouter(dialer)
	if err != nil {
		return nil, err
	}
	getAddr, setAddr := socksAddressAccessors(socksAddr)
	health := &proxyHealthState{recovery: "starting", now: opts.Now}
	ps := &proxySetup{
		router:              router,
		setSocksAddr:        setAddr,
		probeCh:             make(chan struct{}, 1),
		failureCh:           make(chan error, 1),
		setRecoveryState:    health.set,
		recordRouteEvidence: health.recordRouteEvidence,
		setHostState:        health.setHostState,
	}
	ps.proxy = localproxy.NewHTTPProxy(router, ps.httpOptions(instanceID, opts, health, getAddr))
	ps.httpAddr, err = ps.proxy.Start(opts.HTTPListenAddr)
	if err != nil {
		return nil, errors.Join(err, closeProxySetup(ps))
	}
	_, port, err := net.SplitHostPort(ps.httpAddr)
	if err != nil {
		return nil, errors.Join(err, closeProxySetup(ps))
	}
	ps.httpPort, err = parsePort(port)
	if err != nil {
		return nil, errors.Join(err, closeProxySetup(ps))
	}
	return ps, nil
}

func socksAddressAccessors(socksAddr string) (func() string, func(string)) {
	var addrMu sync.RWMutex
	currentSocksAddr := socksAddr
	getSocksAddr := func() string {
		addrMu.RLock()
		defer addrMu.RUnlock()
		return currentSocksAddr
	}
	setSocksAddr := func(addr string) {
		addrMu.Lock()
		currentSocksAddr = addr
		addrMu.Unlock()
	}
	return getSocksAddr, setSocksAddr
}

func (ps *proxySetup) httpOptions(instanceID string, opts Options, healthState *proxyHealthState, getSocksAddr func() string) localproxy.Options {
	brokerID, brokerEpoch := opts.BrokerID, opts.BrokerEpoch
	if brokerID == "" {
		brokerID = instanceID
	}
	if brokerEpoch == "" {
		brokerEpoch = fmt.Sprintf("%d", optionsNow(opts).UnixNano())
	}
	return localproxy.Options{
		InstanceID: instanceID,
		Routes:     opts.Routes,
		HealthProbe: func(ctx context.Context) error {
			return localproxy.ProbeSOCKS5(ctx, getSocksAddr(), 750*time.Millisecond)
		},
		OnBackendFailure: func(failureErr error) {
			healthState.recordBackendFailure()
			// Request failures have their own coalesced channel. Do not also
			// enqueue probeCh: if monitor selects the resume channel first it
			// could drain the generic signal and bypass the request-failure
			// budget entirely.
			select {
			case ps.failureCh <- failureErr:
			default:
			}
		},
		OnTargetFailure: func(target string, failureErr error) {
			// A target-specific request failure is useful evidence, but the
			// monitor still probes the shared backend before deciding whether
			// recovery is warranted. One destination must not take down a
			// healthy tunnel used by other destinations.
			healthState.recordRouteEvidence(target, failureErr)
		},
		HealthDetails: func(context.Context) localproxy.HealthStatus {
			details := healthState.snapshot()
			details.BrokerID = brokerID
			details.BrokerEpoch = brokerEpoch
			details.ActiveGeneration = ps.router.CurrentGeneration()
			return details
		},
	}
}

func closeProxySetup(ps *proxySetup) error {
	var err error
	if ps.proxy != nil {
		err = ps.proxy.Close(context.Background())
	}
	if ps.router != nil {
		err = errors.Join(err, ps.router.Close(context.Background()))
	}
	return err
}
