package localproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestHTTPProxy_HealthEndpoint(t *testing.T) {
	p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
		return nil, io.EOF
	}), Options{InstanceID: "health-id"})

	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = p.Close(context.Background()) }()

	resp, err := http.Get("http://" + httpAddr + "/_pih_proxy/health")
	if err != nil {
		t.Fatalf("GET health: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%s", resp.Status)
	}

	var body struct {
		OK         bool   `json:"ok"`
		InstanceID string `json:"instanceId"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.OK || body.InstanceID != "health-id" {
		t.Fatalf("body=%#v", body)
	}
}

func TestHTTPProxyHealthProbeReportsBackendFailure(t *testing.T) {
	p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
		return nil, errors.New("backend unavailable")
	}), Options{
		InstanceID: "unhealthy-id",
		HealthProbe: func(context.Context) error {
			return errors.New("SOCKS handshake failed")
		},
	})
	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close(context.Background())

	resp, err := http.Get("http://" + httpAddr + "/_pih_proxy/health")
	if err != nil {
		t.Fatalf("GET health: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %s, want 503", resp.Status)
	}
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.OK {
		t.Fatal("unhealthy backend was reported as healthy")
	}
}

func TestHTTPProxyHealthProbeIsSingleFlightAndCached(t *testing.T) {
	var probes atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	p := NewHTTPProxy(nil, Options{
		InstanceID: "health-storm",
		// The assertion is about one shared probe, not the exact TTL
		// boundary. Keep the cache window comfortably above the slowest
		// hosted macOS/Windows burst so late-arriving requests still test
		// the same coalesced observation window.
		HealthProbeTTL:     10 * time.Second,
		HealthProbeTimeout: 2 * time.Second,
		HealthProbe: func(context.Context) error {
			probes.Add(1)
			once.Do(func() { close(entered) })
			<-release
			return nil
		},
	})
	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = p.Close(context.Background()) }()

	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Keep the 256-request storm, but bound simultaneous TCP handshakes so a
	// hosted Windows listener backlog cannot turn the test into a connection
	// refusal test instead of a health single-flight test.
	transport.MaxConnsPerHost = 32
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	start := make(chan struct{})
	results := make(chan error, 256)
	var wg sync.WaitGroup
	for i := 0; i < 256; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resp, err := client.Get("http://" + httpAddr + "/_pih_proxy/health")
			if err == nil {
				_ = resp.Body.Close()
			}
			results <- err
		}()
	}
	close(start)
	select {
	case <-entered:
	case <-testContext(t).Done():
		t.Fatal("health probe did not start")
	}
	if got := probes.Load(); got != 1 {
		t.Fatalf("health probes while 256 requests are waiting = %d, want 1", got)
	}
	close(release)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("health request failed: %v", err)
		}
	}
	if got := probes.Load(); got != 1 {
		t.Fatalf("health probes after coalesced burst = %d, want 1", got)
	}
	transport.CloseIdleConnections()
}

func TestHTTPProxyNotifiesBackendFailureWithoutBlockingRequest(t *testing.T) {
	failures := make(chan error, 1)
	p := NewHTTPProxy(dialerFunc(func(string, string) (net.Conn, error) {
		return nil, errors.New("SOCKS connection reset")
	}), Options{
		OnBackendFailure: func(err error) {
			select {
			case failures <- err:
			default:
			}
		},
	})
	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close(context.Background())

	conn, err := net.DialTimeout("tcp", httpAddr, time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n"); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	status, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if !strings.HasPrefix(status, "HTTP/1.1 502") {
		t.Fatalf("status = %q, want 502", status)
	}
	select {
	case got := <-failures:
		if !strings.Contains(got.Error(), "SOCKS connection reset") {
			t.Fatalf("failure = %v", got)
		}
	case <-testContext(t).Done():
		t.Fatal("backend failure notification was not delivered")
	}
}

func TestHTTPProxyNotifiesBackendFailureForPlainHTTP(t *testing.T) {
	failures := make(chan error, 1)
	p := NewHTTPProxy(dialerFunc(func(string, string) (net.Conn, error) {
		return nil, errors.New("plain HTTP route reset")
	}), Options{
		OnBackendFailure: func(err error) {
			select {
			case failures <- err:
			default:
			}
		},
	})
	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close(context.Background())

	proxyURL, err := url.Parse("http://" + httpAddr)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
	}
	resp, err := client.Get("http://example.com/health")
	if err != nil {
		t.Fatalf("GET via proxy: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %s, want 502", resp.Status)
	}
	select {
	case got := <-failures:
		if !strings.Contains(got.Error(), "plain HTTP route reset") {
			t.Fatalf("failure = %v", got)
		}
	case <-testContext(t).Done():
		t.Fatal("plain HTTP backend failure notification was not delivered")
	}
}

func TestHTTPProxyBackendDeadlineNotifiesWhenRequestContextIsLive(t *testing.T) {
	var failures atomic.Int32
	p := NewHTTPProxy(nil, Options{OnBackendFailure: func(error) {
		failures.Add(1)
	}})
	p.notifyBackendFailureContext(context.Background(), "example.com:443", context.DeadlineExceeded)
	if got := failures.Load(); got != 1 {
		t.Fatalf("live request deadline notifications = %d, want 1", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.notifyBackendFailureContext(ctx, "example.com:443", context.DeadlineExceeded)
	if got := failures.Load(); got != 1 {
		t.Fatalf("canceled request deadline notifications = %d, want 1", got)
	}
}

func TestHTTPProxyReportsTargetAlongsideSharedBackendFailure(t *testing.T) {
	targets := make(chan string, 1)
	p := NewHTTPProxy(dialerFunc(func(string, string) (net.Conn, error) {
		return nil, errors.New("route reset")
	}), Options{
		OnTargetFailure: func(target string, _ error) {
			targets <- target
		},
	})
	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close(context.Background())

	conn, err := net.DialTimeout("tcp", httpAddr, time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "CONNECT graph.microsoft.com:443 HTTP/1.1\r\nHost: graph.microsoft.com:443\r\n\r\n"); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	if _, err := bufio.NewReader(conn).ReadString('\n'); err != nil {
		t.Fatalf("read CONNECT response: %v", err)
	}
	select {
	case got := <-targets:
		if got != "graph.microsoft.com:443" {
			t.Fatalf("target = %q, want graph.microsoft.com:443", got)
		}
	case <-testContext(t).Done():
		t.Fatal("target failure was not reported")
	}
}

func TestHTTPProxyDefaultTimeoutsBoundIdleConnections(t *testing.T) {
	p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
		return nil, io.EOF
	}), Options{})
	if p.idle != defaultHTTPProxyIdleTimeout {
		t.Fatalf("idle timeout = %s, want %s", p.idle, defaultHTTPProxyIdleTimeout)
	}
	if p.tunnelIdle != defaultHTTPProxyTunnelIdleTimeout {
		t.Fatalf("tunnel idle timeout = %s, want %s", p.tunnelIdle, defaultHTTPProxyTunnelIdleTimeout)
	}
	if _, err := p.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = p.Close(context.Background()) }()
	if p.server == nil || p.server.IdleTimeout != defaultHTTPProxyIdleTimeout {
		t.Fatalf("server idle timeout = %v, want %v", p.server, defaultHTTPProxyIdleTimeout)
	}
}

func TestHTTPProxyConnectIdleTunnelClosesBothSides(t *testing.T) {
	upstreamCh := make(chan net.Conn, 1)
	p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
		clientSide, upstreamSide := net.Pipe()
		upstreamCh <- upstreamSide
		return clientSide, nil
	}), Options{TunnelIdleTimeout: 20 * time.Millisecond})
	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = p.Close(context.Background()) }()

	conn, err := net.DialTimeout("tcp", httpAddr, time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer conn.Close()
	_ = openConnectTunnel(t, conn)
	upstream := <-upstreamCh
	defer upstream.Close()

	assertConnClosesSoon(t, conn, "client tunnel")
	assertConnClosesSoon(t, upstream, "upstream tunnel")
}

func TestHTTPProxyCloseClosesActiveHijackedTunnels(t *testing.T) {
	upstreamCh := make(chan net.Conn, 1)
	p := NewHTTPProxy(dialerFunc(func(string, string) (net.Conn, error) {
		clientSide, upstreamSide := net.Pipe()
		upstreamCh <- upstreamSide
		return clientSide, nil
	}), Options{TunnelIdleTimeout: time.Hour})
	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	conn, err := net.DialTimeout("tcp", httpAddr, time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	_ = openConnectTunnel(t, conn)
	upstream := <-upstreamCh

	if err := p.Close(testContext(t)); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_ = conn.SetReadDeadline(testDeadline(t))
	if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("active client tunnel remained open after proxy close")
	}
	_ = upstream.SetReadDeadline(testDeadline(t))
	if _, err := upstream.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("active upstream tunnel remained open after proxy close")
	}
	_ = conn.Close()
	_ = upstream.Close()
}

func TestHTTPProxyConnectTunnelStaysOpenWithOneWayActivity(t *testing.T) {
	synctest.Test(t, testOneWayTunnelActivity)
}

type pipeHijacker struct {
	http.ResponseWriter
	conn net.Conn
}

func (w pipeHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}

func testOneWayTunnelActivity(t *testing.T) {
	const idle, betweenWrites = 750 * time.Millisecond, 150 * time.Millisecond
	conn, proxy := net.Pipe()
	backend, upstream := net.Pipe()
	p := NewHTTPProxy(dialerFunc(func(string, string) (net.Conn, error) {
		return backend, nil
	}), Options{TunnelIdleTimeout: idle})
	request := httptest.NewRequest(http.MethodConnect, "example.com:443", nil)
	response := pipeHijacker{ResponseWriter: httptest.NewRecorder(), conn: proxy}
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.handleConnect(response, request)
	}()
	defer func() {
		_ = conn.Close()
		_ = upstream.Close()
		<-done
	}()

	br := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	resp, err := http.ReadResponse(br, request)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT status = %s, want 200", resp.Status)
	}

	payload := []byte("abcdef")
	got := make([]byte, len(payload))
	for i := range payload {
		time.Sleep(betweenWrites)
		if err := roundTripTunnelByte(conn, upstream, br, payload[i:i+1], got[i:i+1]); err != nil {
			t.Fatalf("one-way tunnel byte %d: %v; got %q", i, err, got[:i])
		}
	}
	if string(got) != string(payload) {
		t.Fatalf("one-way tunnel payload = %q, want %q", got, payload)
	}
}

func roundTripTunnelByte(conn, upstream net.Conn, br *bufio.Reader, sent, received []byte) error {
	deadline := time.Now().Add(time.Second)
	for _, peer := range [...]net.Conn{conn, upstream} {
		if err := peer.SetDeadline(deadline); err != nil {
			return err
		}
	}
	if _, err := upstream.Write(sent); err != nil {
		return err
	}
	_, err := io.ReadFull(br, received)
	return err
}

func TestHTTPProxy_ForwardsPlainHTTP(t *testing.T) {
	originAddr, closeOrigin := startHTTPOrigin(t)
	defer closeOrigin()

	rec := &recordingDialer{}

	p := NewHTTPProxy(rec, Options{InstanceID: "plain-http"})
	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = p.Close(context.Background()) }()

	proxyURL, _ := url.Parse("http://" + httpAddr)
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
	}

	resp, err := client.Get("http://" + originAddr + "/hello")
	if err != nil {
		t.Fatalf("GET via proxy: %v", err)
	}
	defer resp.Body.Close()

	b, _ := io.ReadAll(resp.Body)
	if got := strings.TrimSpace(string(b)); got != "hello" {
		t.Fatalf("body=%q", got)
	}

	if !rec.SawAddr(originAddr) {
		t.Fatalf("expected dialer to see origin addr %q, got %#v", originAddr, rec.Addrs())
	}
}

func TestHTTPProxyPlainHTTPUsesOneShotOriginConnection(t *testing.T) {
	originAddr, requestCloseCh, originClosedCh, closeOrigin := startTrackingHTTPOrigin(t)
	defer closeOrigin()

	p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
		return net.DialTimeout(network, addr, 2*time.Second)
	}), Options{InstanceID: "plain-http-one-shot"})
	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = p.Close(context.Background()) }()

	proxyURL, _ := url.Parse("http://" + httpAddr)
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
	}

	resp, err := client.Get("http://" + originAddr + "/hello")
	if err != nil {
		t.Fatalf("GET via proxy: %v", err)
	}
	_ = resp.Body.Close()

	select {
	case got := <-requestCloseCh:
		if !got {
			t.Fatalf("proxy origin request did not ask the origin server to close the connection")
		}
	case <-testContext(t).Done():
		t.Fatalf("origin request was not observed")
	}

	select {
	case <-originClosedCh:
	case <-testContext(t).Done():
		t.Fatalf("proxied plain HTTP origin connection remained open after response")
	}
}

func TestHTTPProxyRejectsSelfLoopTargets(t *testing.T) {
	var called atomic.Bool
	p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
		called.Store(true)
		return nil, errors.New("dialer should not be called for self-loop target")
	}), Options{InstanceID: "self-loop"})

	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = p.Close(context.Background()) }()

	_, port, err := net.SplitHostPort(httpAddr)
	if err != nil {
		t.Fatalf("split http addr: %v", err)
	}
	targets := []string{
		httpAddr,
		net.JoinHostPort("localhost", port),
	}

	for _, target := range targets {
		t.Run("http_"+target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "http://"+target+"/loop", nil)
			p.handleHTTP(rec, req)
			if rec.Code != http.StatusLoopDetected {
				t.Fatalf("expected 508 for self-loop target %s, got %d", target, rec.Code)
			}
		})

		t.Run("connect_"+target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodConnect, "http://"+target, nil)
			req.Host = target
			p.handleConnect(rec, req)
			if rec.Code != http.StatusLoopDetected {
				t.Fatalf("expected 508 for self-loop CONNECT target %s, got %d", target, rec.Code)
			}
		})
	}

	if called.Load() {
		t.Fatal("dialer was called for a self-loop target")
	}
}

func TestHTTPProxyServeHTTPRejectsSelfLoopTargets(t *testing.T) {
	var called atomic.Bool
	p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
		called.Store(true)
		return nil, errors.New("dialer should not be called for self-loop target")
	}), Options{InstanceID: "self-loop-server"})

	httpAddr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = p.Close(context.Background()) }()

	_, port, err := net.SplitHostPort(httpAddr)
	if err != nil {
		t.Fatalf("split http addr: %v", err)
	}
	targets := []string{
		httpAddr,
		net.JoinHostPort("localhost", port),
	}

	proxyURL, _ := url.Parse("http://" + httpAddr)
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
	}

	for _, target := range targets {
		resp, err := client.Get("http://" + target + "/loop")
		if err != nil {
			t.Fatalf("GET self-loop target %s: %v", target, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusLoopDetected {
			t.Fatalf("expected 508 for self-loop target %s, got %d", target, resp.StatusCode)
		}
	}

	if called.Load() {
		t.Fatal("dialer was called for a self-loop target")
	}
}

func TestHTTPProxySelfTargetDetection(t *testing.T) {
	p := &HTTPProxy{addr: "127.0.0.1:4751", listenerHost: "127.0.0.1"}

	tests := []struct {
		name string
		addr string
		want bool
	}{
		{name: "ipv4 loopback", addr: "127.0.0.1:4751", want: true},
		{name: "localhost", addr: "localhost:4751", want: true},
		{name: "localhost trailing dot", addr: "localhost.:4751", want: true},
		{name: "different ipv6 loopback", addr: "[::1]:4751", want: false},
		{name: "different ipv4 loopback", addr: "127.0.0.2:4751", want: false},
		{name: "different loopback port", addr: "127.0.0.1:4752", want: false},
		{name: "non loopback same port", addr: "192.0.2.10:4751", want: false},
		{name: "hostname same port", addr: "example.com:4751", want: false},
		{name: "missing port", addr: "127.0.0.1", want: false},
		{name: "malformed", addr: "not a host:port", want: false},
		{name: "empty", addr: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := p.isSelfTarget(tt.addr); got != tt.want {
				t.Fatalf("isSelfTarget(%q) = %v, want %v", tt.addr, got, tt.want)
			}
		})
	}
}

func TestHTTPProxySelfTargetDetectionRespectsListenerAddressFamily(t *testing.T) {
	tests := []struct {
		name         string
		listenerHost string
		target       string
		want         bool
	}{
		{name: "ipv4 wildcard owns ipv4 loopback", listenerHost: "0.0.0.0", target: "127.0.0.2:4751", want: true},
		{name: "ipv4 wildcard does not claim ipv6 loopback", listenerHost: "0.0.0.0", target: "[::1]:4751", want: false},
		{name: "ipv6 wildcard owns ipv6 loopback", listenerHost: "::", target: "[::1]:4751", want: true},
		{name: "ipv6 wildcard does not claim ipv4 loopback", listenerHost: "::", target: "127.0.0.1:4751", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &HTTPProxy{addr: "127.0.0.1:4751", listenerHost: tt.listenerHost}
			if got := p.isSelfTarget(tt.target); got != tt.want {
				t.Fatalf("listener %q target %q = %v, want %v", tt.listenerHost, tt.target, got, tt.want)
			}
		})
	}
}

func TestHTTPProxyAllowsDistinctLoopbackListenerOnSamePort(t *testing.T) {
	var dialed atomic.Bool
	p := NewHTTPProxy(dialerFunc(func(string, string) (net.Conn, error) {
		dialed.Store(true)
		return nil, errors.New("distinct loopback test backend")
	}), Options{InstanceID: "distinct-loopback"})
	addr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer p.Close(context.Background())
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	other, err := net.Listen("tcp", net.JoinHostPort("127.0.0.2", port))
	if err != nil {
		t.Skipf("runner does not expose a second IPv4 loopback address: %v", err)
	}
	defer other.Close()

	rec := httptest.NewRecorder()
	target := net.JoinHostPort("127.0.0.2", port)
	req := httptest.NewRequest(http.MethodConnect, "http://"+target, nil)
	req.Host = target
	p.handleConnect(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("distinct loopback CONNECT status = %d, want 502", rec.Code)
	}
	if !dialed.Load() {
		t.Fatal("proxy incorrectly treated a distinct loopback listener as itself")
	}
}

func testDeadline(t *testing.T) time.Time {
	deadline, _ := t.Deadline()
	return deadline
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		ctx, cancel := context.WithDeadline(t.Context(), deadline)
		t.Cleanup(cancel)
		return ctx
	}
	return t.Context()
}

func mustSetTestDeadline(t *testing.T, conn net.Conn) {
	t.Helper()
	if err := conn.SetDeadline(testDeadline(t)); err != nil {
		t.Fatal(err)
	}
}
