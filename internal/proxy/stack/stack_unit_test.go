package stack

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/ssh"
)

func TestStartValidationErrors(t *testing.T) {
	profile := config.Profile{Host: "", Port: 22, User: "u"}
	if _, err := Start(profile, "id", Options{}); err == nil {
		t.Fatalf("expected error for missing host")
	}

	profile = config.Profile{Host: "h", Port: 0, User: "u"}
	if _, err := Start(profile, "id", Options{}); err == nil {
		t.Fatalf("expected error for missing port")
	}

	profile = config.Profile{Host: "h", Port: 22, User: ""}
	if _, err := Start(profile, "id", Options{}); err == nil {
		t.Fatalf("expected error for missing user")
	}

	profile = config.Profile{Host: "h", Port: 22, User: "u"}
	if _, err := Start(profile, "", Options{}); err == nil {
		t.Fatalf("expected error for missing instance id")
	}
}

func TestStackHelpers(t *testing.T) {
	s := &Stack{
		HTTPPort: 1234,
		fatalCh:  make(chan error),
		stopCh:   make(chan struct{}),
	}
	if got := s.HTTPProxyURL(); got != "http://127.0.0.1:1234" {
		t.Fatalf("unexpected HTTPProxyURL: %q", got)
	}
	if s.Fatal() == nil {
		t.Fatalf("expected fatal channel")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	select {
	case <-s.stopCh:
	default:
		t.Fatalf("expected stopCh to be closed")
	}
}

func TestStackCloseIsConcurrentSafe(t *testing.T) {
	synctest.Test(t, testConcurrentStackClose)
}

func testConcurrentStackClose(t *testing.T) {
	var closeHooks atomic.Int32
	release := make(chan struct{})
	s := NewStackForTestWithCloseHook(1234, 2345, func() {
		closeHooks.Add(1)
		<-release
	})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Close(context.Background()); err != nil {
				t.Errorf("Close error: %v", err)
			}
		}()
	}
	synctest.Wait()
	close(release)
	wg.Wait()
	if got := closeHooks.Load(); got != 1 {
		t.Fatalf("close hook calls = %d, want 1", got)
	}
	select {
	case <-s.stopCh:
	default:
		t.Fatal("stopCh was not closed")
	}
}

func TestNewTunnel(t *testing.T) {
	profile := config.Profile{Host: "example.com", Port: 22, User: "alice"}
	if _, err := newTunnel(profile, 12345); err != nil {
		t.Fatalf("newTunnel error: %v", err)
	}
}

func TestStartFailsWhenHTTPPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	profile := config.Profile{Host: "example.com", Port: 22, User: "alice"}
	_, err = Start(profile, "inst-1", Options{
		HTTPListenAddr:    ln.Addr().String(),
		SocksPort:         12345,
		SocksReadyTimeout: 10 * time.Millisecond,
	})
	if err == nil {
		t.Fatalf("expected Start to fail for occupied http port")
	}
}

func TestStartFailsWhenSSHMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skip ssh PATH test on windows")
	}
	t.Setenv("PATH", "")
	profile := config.Profile{Host: "example.com", Port: 22, User: "alice"}
	_, err := Start(profile, "inst-ssh-missing", Options{
		SocksPort:         12345,
		SocksReadyTimeout: 10 * time.Millisecond,
	})
	if err == nil {
		t.Fatalf("expected Start to fail when ssh is missing")
	}
}

func TestSocksPortReservationPreventsCollision(t *testing.T) {
	// Verify the reservation pattern: holding a listener prevents
	// another :0 bind from grabbing the same port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	reserved := ln.Addr().(*net.TCPAddr).Port

	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		ln.Close()
		t.Fatalf("listen2: %v", err)
	}
	other := ln2.Addr().(*net.TCPAddr).Port
	ln2.Close()
	ln.Close()

	if reserved == other {
		t.Fatalf("expected different ports when first is held, both got %d", reserved)
	}
}

func TestStartWithAutoSocksPortFailsCleanly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skip ssh PATH test on windows")
	}
	// Verify Start with SocksPort=0 (auto-select + reservation path)
	// cleans up properly when SSH is missing.
	t.Setenv("PATH", "")

	profile := config.Profile{Host: "example.com", Port: 22, User: "alice"}
	_, err := Start(profile, "inst-auto-socks", Options{
		SocksPort:         0,
		SocksReadyTimeout: 10 * time.Millisecond,
	})
	if err == nil {
		t.Fatalf("expected Start to fail when ssh is missing")
	}
}

// ---------------------------------------------------------------------------
// reservePort / setupHTTPProxy helpers
// ---------------------------------------------------------------------------

func TestReservePort(t *testing.T) {
	port, ln, err := reservePort()
	if err != nil {
		t.Fatalf("reservePort: %v", err)
	}
	defer ln.Close()

	if port <= 0 || port > 65535 {
		t.Fatalf("invalid port: %d", port)
	}
	// Port must be held — binding the same port should fail.
	_, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err == nil {
		t.Fatalf("expected bind to fail while port is reserved")
	}
}

func TestReservePortReleaseMakesPortBindable(t *testing.T) {
	port, ln, err := reservePort()
	if err != nil {
		t.Fatalf("reservePort: %v", err)
	}
	ln.Close()

	ln2, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("expected port to be bindable after release: %v", err)
	}
	ln2.Close()
}

func TestSetupHTTPProxy(t *testing.T) {
	// socksAddr doesn't need a real SOCKS server — the dialer is lazy.
	ps, err := setupHTTPProxy("127.0.0.1:19999", "127.0.0.1:0", "test-id")
	if err != nil {
		t.Fatalf("setupHTTPProxy: %v", err)
	}
	defer closeProxySetup(ps)

	if ps.httpPort <= 0 {
		t.Fatalf("invalid httpPort: %d", ps.httpPort)
	}
	if ps.httpAddr == "" {
		t.Fatalf("empty httpAddr")
	}
	if ps.proxy == nil {
		t.Fatalf("nil proxy")
	}
}

func TestSetupHTTPProxyHealthEndpoint(t *testing.T) {
	socks, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks: %v", err)
	}
	defer socks.Close()
	socksDone := make(chan struct{})
	go func() {
		defer close(socksDone)
		conn, err := socks.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		greeting := make([]byte, 3)
		if _, err := io.ReadFull(conn, greeting); err == nil {
			_, _ = conn.Write([]byte{5, 0})
		}
	}()

	ps, err := setupHTTPProxyWithIdentity(socks.Addr().String(), "127.0.0.1:0", "inst-health-42", "broker-stable-42", "epoch-7")
	if err != nil {
		t.Fatalf("setupHTTPProxy: %v", err)
	}
	defer closeProxySetup(ps)

	client := &http.Client{
		Transport: &http.Transport{Proxy: nil},
		Timeout:   time.Second,
	}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/_pih_proxy/health", ps.httpPort))
	if err != nil {
		t.Fatalf("GET health: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		t.Fatalf("unexpected status: %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["instanceId"] != "inst-health-42" {
		t.Fatalf("unexpected instanceId: %v", body["instanceId"])
	}
	if body["brokerId"] != "broker-stable-42" {
		t.Fatalf("unexpected brokerId: %v", body["brokerId"])
	}
	if body["brokerEpoch"] != "epoch-7" {
		t.Fatalf("unexpected brokerEpoch: %v", body["brokerEpoch"])
	}
	if body["alive"] != true || body["tunnelReady"] != true {
		t.Fatalf("unexpected health readiness: %#v", body)
	}
	if generation, ok := body["activeGeneration"].(float64); !ok || generation < 1 {
		t.Fatalf("unexpected activeGeneration: %#v", body["activeGeneration"])
	}
	_ = socks.Close()
	<-socksDone
}

func TestSetupHTTPProxyHealthFollowsActiveSocksAddress(t *testing.T) {
	listenGreeting := func() (net.Listener, <-chan struct{}) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen socks: %v", err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer conn.Close()
					greeting := make([]byte, 3)
					if _, err := io.ReadFull(conn, greeting); err == nil {
						_, _ = conn.Write([]byte{5, 0})
					}
				}(conn)
			}
		}()
		return ln, done
	}

	first, firstDone := listenGreeting()
	second, secondDone := listenGreeting()
	ps, err := setupHTTPProxy(first.Addr().String(), "127.0.0.1:0", "inst-health-switch")
	if err != nil {
		t.Fatalf("setupHTTPProxy: %v", err)
	}
	defer closeProxySetup(ps)

	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: time.Second}
	check := func() {
		t.Helper()
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/_pih_proxy/health", ps.httpPort))
		if err != nil {
			t.Fatalf("GET health: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("health status = %d, want %d", resp.StatusCode, http.StatusOK)
		}
	}
	check()
	if ps.setSocksAddr == nil {
		t.Fatal("setupHTTPProxy did not expose active SOCKS address setter")
	}
	ps.setSocksAddr(second.Addr().String())
	first.Close()
	<-firstDone
	check()
	second.Close()
	<-secondDone
}

func TestSetupHTTPProxyBackendFailureSignalsAreCoalesced(t *testing.T) {
	const requests = 20
	ps := setupRejectingProxy(t)
	for i := range requests {
		if err := sendRejectedConnect(t, ps.httpAddr); err != nil {
			t.Fatalf("failure request %d did not reach handler: %v", i, err)
		}
	}
	assertOneBackendFailureSignal(t, ps)
	select {
	case <-ps.probeCh:
		t.Fatal("backend failure also queued a generic resume probe")
	default:
	}
}

func TestSetupHTTPProxyBackendFailureStormCountsRawRequestsAndOneSignal(t *testing.T) {
	const requests, maxConcurrent = 256, 32
	ps := setupRejectingProxy(t)
	start := make(chan struct{})
	connections := make(chan struct{}, maxConcurrent)
	results := make(chan error, requests)
	var wg sync.WaitGroup
	for range requests {
		wg.Go(func() {
			<-start
			connections <- struct{}{}
			defer func() { <-connections }()
			results <- sendRejectedConnect(t, ps.httpAddr)
		})
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("failure storm request did not reach handler: %v", err)
		}
	}

	assertOneBackendFailureSignal(t, ps)
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	ctx, cancel := proxyTestContext(t)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ps.httpAddr+"/_pih_proxy/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("health after failure storm: %v", err)
	}
	defer resp.Body.Close()
	var body struct {
		BackendFailures uint64 `json:"backendFailures"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode health after failure storm: %v", err)
	}
	if body.BackendFailures != requests {
		t.Fatalf("raw backend failures = %d, want %d", body.BackendFailures, requests)
	}
}

func proxyTestContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		return context.WithDeadline(t.Context(), deadline)
	}
	return context.WithCancel(t.Context())
}

func proxyTestDone(t *testing.T) <-chan struct{} {
	t.Helper()
	ctx, cancel := proxyTestContext(t)
	t.Cleanup(cancel)
	return ctx.Done()
}

func assertOneBackendFailureSignal(t *testing.T, ps *proxySetup) {
	t.Helper()
	if signals := len(ps.failureCh); signals != 1 {
		t.Fatalf("coalesced backend failure signals = %d, want 1", signals)
	}
}

func setupRejectingProxy(t *testing.T) *proxySetup {
	t.Helper()
	ps, err := setupHTTPProxy("127.0.0.1:1", "127.0.0.1:0", "inst-failure")
	if err != nil {
		t.Fatalf("setupHTTPProxy: %v", err)
	}
	t.Cleanup(func() {
		if err := closeProxySetup(ps); err != nil {
			t.Error(err)
		}
	})
	// Fail the active backend deterministically. A closed TCP port can take
	// seconds to reject a dial on Windows.
	if _, err := ps.router.Swap(rejectedBackend{}); err != nil {
		t.Fatal(err)
	}
	return ps
}

type rejectedBackend struct{}

func (rejectedBackend) Dial(string, string) (net.Conn, error) {
	return nil, errors.New("test SOCKS backend unavailable")
}

func (d rejectedBackend) DialContext(_ context.Context, network, addr string) (net.Conn, error) {
	return d.Dial(network, addr)
}

func sendRejectedConnect(t *testing.T, addr string) error {
	t.Helper()
	ctx, cancel := proxyTestContext(t)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("dial proxy: %w", err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if _, err := io.WriteString(conn, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n"); err != nil {
		return fmt.Errorf("write proxy request: %w", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return fmt.Errorf("read proxy response: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		return fmt.Errorf("CONNECT status = %s, want 502", resp.Status)
	}
	return nil
}

func TestSetupHTTPProxyFailsOnOccupiedPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	_, err = setupHTTPProxy("127.0.0.1:19999", ln.Addr().String(), "test-id")
	if err == nil {
		t.Fatalf("expected error when HTTP port is occupied")
	}
}

// TestReservationEnsuresDifferentPorts verifies end-to-end that holding a
// reservation while the HTTP proxy binds :0 prevents port collision.
func TestReservationEnsuresDifferentPorts(t *testing.T) {
	port, ln, err := reservePort()
	if err != nil {
		t.Fatalf("reservePort: %v", err)
	}

	socksAddr := fmt.Sprintf("127.0.0.1:%d", port)
	ps, err := setupHTTPProxy(socksAddr, "127.0.0.1:0", "test-inst")
	if err != nil {
		ln.Close()
		t.Fatalf("setupHTTPProxy: %v", err)
	}
	defer ps.proxy.Close(context.Background())
	ln.Close()

	if ps.httpPort == port {
		t.Fatalf("HTTP port %d collided with reserved SOCKS port %d", ps.httpPort, port)
	}
}

// ---------------------------------------------------------------------------
// Start retry / canRetry behaviour
// ---------------------------------------------------------------------------

// failedStartTunnel reports an immediate tunnel exit without relying on OS
// process scheduling. Process lifecycle behavior is tested in the SSH package.
type failedStartTunnel struct{ done chan struct{} }

func (t *failedStartTunnel) Start() error             { close(t.done); return nil }
func (t *failedStartTunnel) Stop(time.Duration) error { return nil }
func (t *failedStartTunnel) Done() <-chan struct{}    { return t.done }
func (t *failedStartTunnel) Wait() error              { return fmt.Errorf("test tunnel exited") }

func countFailedTunnels(t *testing.T) (*int, func(config.Profile, int) (tunnelProcess, error)) {
	t.Helper()
	count := new(int)
	factory := func(config.Profile, int) (tunnelProcess, error) {
		*count++
		return &failedStartTunnel{done: make(chan struct{})}, nil
	}
	return count, factory
}

func TestStartRetriesWithAutoPort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skip on windows")
	}

	count, factory := countFailedTunnels(t)

	profile := config.Profile{
		Host:    "example.com",
		Port:    22,
		User:    "alice",
		SSHArgs: []string{"-o", "StrictHostKeyChecking=accept-new"},
	}
	st, err := Start(profile, "inst-retry-auto", Options{newTunnel: factory,
		SocksPort:         0,
		SocksReadyTimeout: 50 * time.Millisecond,
		TunnelStopGrace:   200 * time.Millisecond,
	})
	if st != nil {
		_ = st.Close(context.Background())
	}
	if err == nil {
		t.Fatalf("expected error with non-functional SSH")
	}

	// maxPortRetries=3 → 4 attempts (initial + 3 retries).
	if *count != 4 || !strings.Contains(err.Error(), "test tunnel exited") {
		t.Fatalf("expected 4 failed tunnel attempts, got %d, error: %v", *count, err)
	}
}

func TestStartExplicitPortDoesNotRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skip on windows")
	}

	count, factory := countFailedTunnels(t)

	// Use a port that is free. The fake SSH never opens the SOCKS listener, so
	// Start should fail after a single invocation without retrying the explicit
	// port.
	tmpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	explicitPort := tmpLn.Addr().(*net.TCPAddr).Port
	tmpLn.Close()

	profile := config.Profile{
		Host:    "example.com",
		Port:    22,
		User:    "alice",
		SSHArgs: []string{"-o", "StrictHostKeyChecking=accept-new"},
	}
	st, err := Start(profile, "inst-retry-explicit", Options{newTunnel: factory,
		SocksPort:         explicitPort,
		SocksReadyTimeout: 50 * time.Millisecond,
		TunnelStopGrace:   200 * time.Millisecond,
	})
	if st != nil {
		_ = st.Close(context.Background())
	}
	if err == nil {
		t.Fatalf("expected error with non-functional SSH")
	}

	if *count != 1 || !strings.Contains(err.Error(), "test tunnel exited") {
		t.Fatalf("expected 1 failed tunnel attempt (no retry with explicit port), got %d, error: %v", *count, err)
	}
}

// ---------------------------------------------------------------------------
// monitor
// ---------------------------------------------------------------------------

func TestMonitorReportsFatalOnImmediateExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skip shell script test on windows")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "ssh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatalf("write script: %v", err)
	}
	t.Setenv("PATH", dir)

	tun, err := ssh.NewTunnel(ssh.TunnelConfig{
		Host:      "example.com",
		Port:      22,
		User:      "alice",
		SocksPort: 12345,
	})
	if err != nil {
		t.Fatalf("NewTunnel error: %v", err)
	}
	if err := tun.Start(); err != nil {
		t.Fatalf("Start error: %v", err)
	}

	s := &Stack{
		Profile:   config.Profile{Host: "example.com", Port: 22, User: "alice"},
		SocksPort: 12345,
		tunnel:    tun,
		fatalCh:   make(chan error, 1),
		stopCh:    make(chan struct{}),
	}

	go s.monitor(Options{MaxRestarts: 0, RestartBackoff: 5 * time.Millisecond})

	select {
	case err := <-s.fatalCh:
		if err == nil {
			t.Fatalf("expected fatal error")
		}
	case <-proxyTestDone(t):
		t.Fatalf("timeout waiting for fatal error")
	}
}

func TestMonitorDoesNotRestartTunnelAfterCloseDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		initial := &failedStartTunnel{done: make(chan struct{})}
		if err := initial.Start(); err != nil {
			t.Fatal(err)
		}
		restarts, factory := countFailedTunnels(t)
		s := &Stack{
			Profile: config.Profile{Host: "example.com", Port: 22, User: "alice"},
			tunnel:  initial,
			fatalCh: make(chan error, 1),
			stopCh:  make(chan struct{}),
		}
		const backoff = time.Hour
		start := time.Now()
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.monitor(Options{MaxRestarts: 1, RestartBackoff: backoff, newTunnel: factory})
		}()

		// The initial exit is already ready, so the monitor can only block in backoff.
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("monitor exited before Close")
		default:
		}
		if err := s.Close(context.Background()); err != nil {
			t.Fatalf("Close error: %v", err)
		}
		<-done

		if waited := time.Since(start); waited != 0 {
			t.Fatalf("Close did not interrupt the backoff: waited %v", waited)
		}
		if *restarts != 0 {
			t.Fatalf("monitor attempted %d restarts after the initial exit", *restarts)
		}
		select {
		case err := <-s.fatalCh:
			t.Fatalf("unexpected fatal after Close: %v", err)
		default:
		}
	})
}
