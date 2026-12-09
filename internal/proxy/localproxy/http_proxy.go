package localproxy

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	xproxy "golang.org/x/net/proxy"
)

type Dialer interface {
	Dial(network, addr string) (net.Conn, error)
}

// ContextDialer is an optional extension implemented by dialers that can
// cancel an in-flight connection attempt. Dialer is intentionally kept as the
// small compatibility interface used by existing callers; HTTPProxy prefers
// ContextDialer whenever it is available.
type ContextDialer interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

// HeaderContextDialer is implemented by a dialer that connects to another
// HTTP proxy before establishing the requested upstream connection. Headers
// are kept separate from the origin request so internal chain metadata is not
// leaked to the final destination.
type HeaderContextDialer interface {
	DialContextWithHeaders(ctx context.Context, network, addr string, headers http.Header) (net.Conn, error)
}

// HostResolver is injectable so DNS alias loop detection can be tested
// deterministically without changing the runner's resolver configuration.
type HostResolver func(context.Context, string) ([]net.IP, error)

const (
	// These headers are only forwarded to another HeaderContextDialer. They are
	// removed before an HTTP request is sent to an origin server.
	ProxyHopHeader      = "X-Pih-Proxy-Hop"
	ProxyChainHeader    = "X-Pih-Proxy-Chain"
	defaultProxyMaxHops = 8
	HealthPath          = "/_pih_proxy/health"
)

var (
	ErrProxyHopLimitExceeded = errors.New("proxy hop limit exceeded")
	ErrProxyChainLoop        = errors.New("proxy chain loop detected")
)

// HealthStatus contains additive broker-level health information. The legacy
// ok/instanceId fields remain the compatibility contract for existing
// callers; these fields let newer callers distinguish a live HTTP listener
// from a ready backend generation.
type HealthStatus struct {
	Alive       bool `json:"alive"`
	TunnelReady bool `json:"tunnelReady"`
	// RouteEvidence records target-specific connectivity observed through the
	// active backend. It is intentionally additive so old health consumers can
	// continue using ok/tunnelReady.
	RouteEvidence        map[string]RouteEvidence `json:"routeEvidence,omitempty"`
	CapabilityRouteReady bool                     `json:"capabilityRouteReady"`
	BrokerID             string                   `json:"brokerId,omitempty"`
	BrokerEpoch          string                   `json:"brokerEpoch,omitempty"`
	ActiveGeneration     uint64                   `json:"activeGeneration,omitempty"`
	Recovery             string                   `json:"recovery,omitempty"`
	PowerState           string                   `json:"powerState,omitempty"`
	HostNetworkState     string                   `json:"hostNetworkState,omitempty"`
	HostReady            bool                     `json:"hostReady"`
	LastHostEventAt      time.Time                `json:"lastHostEventAt,omitempty"`
	LastHostProbeAt      time.Time                `json:"lastHostProbeAt,omitempty"`
	HostProbeCount       uint64                   `json:"hostProbeCount,omitempty"`
	RecoveryGeneration   uint64                   `json:"recoveryGeneration,omitempty"`
	CandidateActive      bool                     `json:"candidateActive"`
	LastRecoveryCause    string                   `json:"lastRecoveryCause,omitempty"`
	LastProbeAt          time.Time                `json:"lastProbeAt,omitempty"`
	LastProbeError       string                   `json:"lastProbeError,omitempty"`
	ProbeCount           uint64                   `json:"probeCount,omitempty"`
	RecoveryCount        uint64                   `json:"recoveryCount,omitempty"`
	BackendFailures      uint64                   `json:"backendFailures,omitempty"`
}

type RouteEvidence struct {
	Target        string    `json:"target"`
	Ready         bool      `json:"ready"`
	LastSuccessAt time.Time `json:"lastSuccessAt,omitempty"`
	LastFailureAt time.Time `json:"lastFailureAt,omitempty"`
	LastError     string    `json:"lastError,omitempty"`
	ExpiresAt     time.Time `json:"expiresAt,omitempty"`
}

type HTTPProxy struct {
	instanceID       string
	proxyID          string
	maxProxyHops     int
	dialer           Dialer
	routes           *HostRoutes
	direct           net.Dialer
	health           func(context.Context) error
	details          func(context.Context) HealthStatus
	failure          func(error)
	targetFailure    func(string, error)
	resolveHost      HostResolver
	lookupTimeout    time.Duration
	forwardChainMeta bool
	idle             time.Duration
	tunnelIdle       time.Duration

	mu              sync.Mutex
	listener        net.Listener
	server          *http.Server
	addr            string
	listenerHost    string
	closing         bool
	tunnels         map[*proxyTunnel]struct{}
	probeCount      atomic.Uint64
	backendFailures atomic.Uint64

	healthMu          sync.Mutex
	healthCached      bool
	healthCachedAt    time.Time
	healthCachedError error
	healthInFlight    chan struct{}
	healthTTL         time.Duration
	healthTimeout     time.Duration
}

type proxyTunnel struct {
	client   net.Conn
	upstream net.Conn
}

type Options struct {
	Routes     *HostRoutes
	InstanceID string
	// ProxyID identifies this HTTP hop in internal chain metadata. It defaults
	// to InstanceID and detects A->B->A before the generic hop budget ends.
	ProxyID           string
	MaxProxyHops      int
	IdleTimeout       time.Duration
	TunnelIdleTimeout time.Duration
	// ResolveHost is used only for a same-port hostname target. The default
	// resolver is bounded by SelfTargetLookupTimeout.
	ResolveHost             HostResolver
	SelfTargetLookupTimeout time.Duration
	// HealthProbe, when set, verifies the backend before health is reported.
	// This keeps a live HTTP listener with a dead SOCKS tunnel from being
	// mistaken for a reusable proxy instance.
	HealthProbe func(context.Context) error
	// OnBackendFailure receives a non-blocking notification when a request
	// cannot establish its upstream connection. Callers should coalesce the
	// notification and decide whether a stronger probe/recovery is needed.
	OnBackendFailure func(error)
	// OnTargetFailure records the concrete destination that failed. This is
	// deliberately separate from OnBackendFailure so health reporting can keep
	// per-target evidence without making every target failure restart a healthy
	// shared SOCKS backend.
	OnTargetFailure func(string, error)
	// HealthDetails supplies additive broker/generation information for the
	// health response. The basic alive/tunnelReady fields are filled by the
	// HTTP proxy itself.
	HealthDetails func(context.Context) HealthStatus
	// HealthProbeTTL coalesces health checks that arrive during the same short
	// observation window. It prevents a reuse/monitor burst from creating one
	// SOCKS handshake per HTTP health request.
	HealthProbeTTL time.Duration
	// HealthProbeTimeout bounds the shared probe independently from the first
	// request's context. A canceled waiter must not cancel the probe used by
	// the other waiters.
	HealthProbeTimeout time.Duration
}

const (
	defaultHTTPProxyIdleTimeout       = 2 * time.Minute
	defaultHTTPProxyTunnelIdleTimeout = 30 * time.Minute
	defaultHTTPProxyHealthProbeTTL    = 250 * time.Millisecond
	defaultHTTPProxyHealthTimeout     = 750 * time.Millisecond
	defaultSelfTargetLookupTimeout    = 100 * time.Millisecond
)

func NewHTTPProxy(d Dialer, opts Options) *HTTPProxy {
	idle := opts.IdleTimeout
	if idle == 0 {
		idle = defaultHTTPProxyIdleTimeout
	}
	tunnelIdle := opts.TunnelIdleTimeout
	if tunnelIdle == 0 {
		tunnelIdle = defaultHTTPProxyTunnelIdleTimeout
	}
	healthTTL := opts.HealthProbeTTL
	if healthTTL <= 0 {
		healthTTL = defaultHTTPProxyHealthProbeTTL
	}
	healthTimeout := opts.HealthProbeTimeout
	if healthTimeout <= 0 {
		healthTimeout = defaultHTTPProxyHealthTimeout
	}
	proxyID := strings.TrimSpace(opts.ProxyID)
	if proxyID == "" {
		proxyID = strings.TrimSpace(opts.InstanceID)
	}
	maxProxyHops := opts.MaxProxyHops
	if maxProxyHops <= 0 {
		maxProxyHops = defaultProxyMaxHops
	}
	lookupTimeout := opts.SelfTargetLookupTimeout
	if lookupTimeout <= 0 {
		lookupTimeout = defaultSelfTargetLookupTimeout
	}
	resolveHost := opts.ResolveHost
	if resolveHost == nil {
		resolveHost = defaultHostResolver
	}
	_, forwardChainMeta := d.(HeaderContextDialer)
	return &HTTPProxy{
		instanceID:       opts.InstanceID,
		proxyID:          proxyID,
		maxProxyHops:     maxProxyHops,
		dialer:           d,
		routes:           opts.Routes,
		direct:           net.Dialer{Timeout: 10 * time.Second},
		health:           opts.HealthProbe,
		details:          opts.HealthDetails,
		failure:          opts.OnBackendFailure,
		targetFailure:    opts.OnTargetFailure,
		resolveHost:      resolveHost,
		lookupTimeout:    lookupTimeout,
		forwardChainMeta: forwardChainMeta,
		idle:             idle,
		tunnelIdle:       tunnelIdle,
		tunnels:          make(map[*proxyTunnel]struct{}),
		healthTTL:        healthTTL,
		healthTimeout:    healthTimeout,
	}
}

func NewSOCKS5Dialer(socksAddr string, timeout time.Duration) (Dialer, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	d, err := xproxy.SOCKS5("tcp", socksAddr, nil, nil)
	if err != nil {
		return nil, err
	}
	return socks5Dialer{socksAddr, net.Dialer{Timeout: timeout}, d.(socksHandshake)}, nil
}

type socksHandshake interface {
	DialWithConn(context.Context, net.Conn, string, string) (net.Addr, error)
}

type socks5Dialer struct {
	address string
	dialer  net.Dialer
	socks   socksHandshake
}

func (d socks5Dialer) Dial(network, addr string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, addr)
}

func (d socks5Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, d.dialer.Timeout)
	defer cancel()
	conn, err := d.dialer.DialContext(ctx, "tcp", d.address)
	if err != nil {
		return nil, err
	}
	if _, err := d.socks.DialWithConn(ctx, conn, network, addr); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

type dialerFunc func(network, addr string) (net.Conn, error)

func (d dialerFunc) Dial(network, addr string) (net.Conn, error) { return d(network, addr) }

func dialContextFallback(ctx context.Context, d Dialer, network, addr string) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	type result struct {
		conn net.Conn
		err  error
	}
	resultCh := make(chan result, 1)
	go func() {
		conn, err := d.Dial(network, addr)
		select {
		case resultCh <- result{conn: conn, err: err}:
		case <-ctx.Done():
			if conn != nil {
				_ = conn.Close()
			}
		}
	}()

	select {
	case result := <-resultCh:
		return result.conn, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *HTTPProxy) Start(listenAddr string) (actualAddr string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.listener != nil {
		return "", errors.New("proxy already started")
	}

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return "", err
	}

	srv := &http.Server{
		Handler:           http.HandlerFunc(p.serveHTTP),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       p.idle,
	}

	p.listener = ln
	p.server = srv
	p.closing = false
	p.addr = ln.Addr().String()
	if host, _, splitErr := net.SplitHostPort(p.addr); splitErr == nil {
		p.listenerHost = normalizeListenerHost(host)
	}

	go func() {
		_ = srv.Serve(ln)
	}()

	return ln.Addr().String(), nil
}

func (p *HTTPProxy) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	p.mu.Lock()
	srv := p.server
	ln := p.listener
	p.server = nil
	p.listener = nil
	p.addr = ""
	p.listenerHost = ""
	p.closing = true
	tunnels := make([]*proxyTunnel, 0, len(p.tunnels))
	for tunnel := range p.tunnels {
		tunnels = append(tunnels, tunnel)
	}
	p.tunnels = make(map[*proxyTunnel]struct{})
	p.mu.Unlock()
	for _, tunnel := range tunnels {
		_ = tunnel.client.Close()
		_ = tunnel.upstream.Close()
	}

	var closeErr error
	if ln != nil {
		if err := ln.Close(); err != nil && !isClosedNetworkError(err) {
			closeErr = err
		}
	}
	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil && !isClosedNetworkError(err) {
			closeErr = errors.Join(closeErr, err)
			// Shutdown intentionally waits for active handlers. If the caller's
			// deadline expires, force-close ordinary HTTP connections as the final
			// cleanup fence so a stuck dialer cannot keep the proxy process alive.
			if ctx.Err() != nil {
				if forceErr := srv.Close(); forceErr != nil && !isClosedNetworkError(forceErr) {
					closeErr = errors.Join(closeErr, forceErr)
				}
			}
		}
	}
	return closeErr
}

func isClosedNetworkError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, net.ErrClosed) || errors.Is(err, http.ErrServerClosed) {
		return true
	}
	return strings.Contains(err.Error(), "use of closed network connection")
}

func (p *HTTPProxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == HealthPath {
		p.serveHealth(w, r)
		return
	}

	if strings.EqualFold(r.Method, http.MethodConnect) {
		p.handleConnect(w, r)
		return
	}

	p.handleHTTP(w, r)
}

func (p *HTTPProxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	dest := r.Host
	if dest == "" {
		http.Error(w, "missing host", http.StatusBadRequest)
		return
	}
	forwardHeaders, err := p.nextProxyHeaders(r.Context(), r.Header)
	if err != nil {
		http.Error(w, err.Error(), proxyAdmissionStatus(err))
		return
	}
	if p.isSelfTargetContext(r.Context(), dest) {
		http.Error(w, "refusing to proxy request back to this pih listener", http.StatusLoopDetected)
		return
	}

	upstream, err := p.dialContextWithHeaders(r.Context(), "tcp", dest, forwardHeaders)
	if err != nil {
		p.notifyBackendFailureContext(r.Context(), dest, err)
		http.Error(w, "dial upstream: "+err.Error(), http.StatusBadGateway)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}

	clientConn, buffered, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		http.Error(w, "hijack: "+err.Error(), http.StatusInternalServerError)
		return
	}
	tunnel, ok := p.registerTunnel(clientConn, upstream)
	if !ok {
		return
	}

	if _, err := tunnel.client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		p.unregisterTunnel(tunnel)
		_ = tunnel.client.Close()
		_ = tunnel.upstream.Close()
		return
	}

	p.copyTunnel(tunnel, buffered.Reader)
}

func (p *HTTPProxy) registerTunnel(clientConn, upstream net.Conn) (*proxyTunnel, bool) {
	tunnel := &proxyTunnel{client: clientConn, upstream: upstream}
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		_ = clientConn.Close()
		_ = upstream.Close()
		return nil, false
	}
	if p.tunnels == nil {
		p.tunnels = make(map[*proxyTunnel]struct{})
	}
	p.tunnels[tunnel] = struct{}{}
	p.mu.Unlock()
	return tunnel, true
}

func (p *HTTPProxy) unregisterTunnel(tunnel *proxyTunnel) {
	if tunnel == nil {
		return
	}
	p.mu.Lock()
	delete(p.tunnels, tunnel)
	p.mu.Unlock()
}

func (p *HTTPProxy) copyTunnel(tunnel *proxyTunnel, clientReader io.Reader) {
	if tunnel == nil {
		return
	}
	defer p.unregisterTunnel(tunnel)
	clientConn, upstream := tunnel.client, tunnel.upstream
	var once sync.Once
	closeBoth := func() {
		_ = clientConn.Close()
		_ = upstream.Close()
	}
	defer once.Do(closeBoth)
	resetDeadline := func() {
		if p.tunnelIdle <= 0 {
			return
		}
		deadline := time.Now().Add(p.tunnelIdle)
		_ = clientConn.SetReadDeadline(deadline)
		_ = upstream.SetReadDeadline(deadline)
	}
	resetDeadline()
	done := make(chan struct{}, 2)
	copyDirection := func(dst net.Conn, src io.Reader) {
		if err := copyTunnelDirection(dst, src, resetDeadline); err != nil {
			once.Do(closeBoth)
		}
		done <- struct{}{}
	}
	go copyDirection(upstream, clientReader)
	go copyDirection(clientConn, upstream)
	<-done
	<-done
}

func copyTunnelDirection(dst net.Conn, src io.Reader, markActive func()) error {
	buf := make([]byte, 32*1024)
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			markActive()
			if _, writeErr := dst.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
		}
		if errors.Is(readErr, io.EOF) {
			return closeWrite(dst)
		}
		if readErr != nil {
			return readErr
		}
	}
}

func closeWrite(conn net.Conn) error {
	if tcp, ok := conn.(interface{ CloseWrite() error }); ok {
		return tcp.CloseWrite()
	}
	return errors.ErrUnsupported
}

func (p *HTTPProxy) handleHTTP(w http.ResponseWriter, r *http.Request) {
	forwardHeaders, err := p.nextProxyHeaders(r.Context(), r.Header)
	if err != nil {
		http.Error(w, err.Error(), proxyAdmissionStatus(err))
		return
	}
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.Header.Del("Proxy-Connection")
	outReq.Header.Del("Proxy-Authorization")
	// Chain metadata is transported out-of-band to another proxy-capable
	// dialer. It must not be exposed to the origin server.
	outReq.Header.Del(ProxyHopHeader)
	outReq.Header.Del(ProxyChainHeader)
	dest := outReq.URL.Host
	if dest == "" {
		dest = outReq.Host
	}
	if p.isSelfTargetContext(r.Context(), dest) {
		http.Error(w, "refusing to proxy request back to this pih listener", http.StatusLoopDetected)
		return
	}

	tr := &http.Transport{
		Proxy:                 nil,
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     false,
		ResponseHeaderTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return p.dialContextWithHeaders(ctx, network, addr, forwardHeaders)
		},
	}
	defer tr.CloseIdleConnections()

	resp, err := tr.RoundTrip(outReq)
	if err != nil {
		p.notifyBackendFailureContext(outReq.Context(), dest, err)
		http.Error(w, "round trip: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		// Closing the response normally would mark a truncated body complete.
		panic(http.ErrAbortHandler)
	}
}

func (p *HTTPProxy) notifyBackendFailureContext(ctx context.Context, target string, err error) {
	if err == nil || p.routes.selectRoute(target) == DirectRoute {
		return
	}
	// A transport response-header timeout can wrap context.DeadlineExceeded
	// while the proxy request itself is still live. Suppress only a request
	// context cancellation; a live request that times out upstream is a real
	// backend failure and must participate in recovery admission.
	if ctx != nil && ctx.Err() != nil {
		return
	}
	p.backendFailures.Add(1)
	if p.failure != nil {
		p.failure(err)
	}
	if p.targetFailure != nil {
		p.targetFailure(target, err)
	}
}

func (p *HTTPProxy) dialContextWithHeaders(ctx context.Context, network, addr string, headers http.Header) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if p.routes.selectRoute(addr) == DirectRoute {
		return p.direct.DialContext(ctx, network, addr)
	}
	p.mu.Lock()
	d := p.dialer
	p.mu.Unlock()
	if d == nil {
		return nil, errors.New("proxy dialer is unavailable")
	}
	if hd, ok := d.(HeaderContextDialer); ok {
		return hd.DialContextWithHeaders(ctx, network, addr, headers.Clone())
	}
	if cd, ok := d.(ContextDialer); ok {
		return cd.DialContext(ctx, network, addr)
	}
	return dialContextFallback(ctx, d, network, addr)
}

func copyHeader(dst, src http.Header) {
	for k, vv := range src {
		dst.Del(k)
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
}
