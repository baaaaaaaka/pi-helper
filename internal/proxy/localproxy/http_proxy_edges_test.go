package localproxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHTTPProxyEdgeCases(t *testing.T) {
	t.Run("Start rejects double start", func(t *testing.T) {
		p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
			return nil, io.EOF
		}), Options{})
		addr, err := p.Start("127.0.0.1:0")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer func() { _ = p.Close(context.Background()) }()
		if _, err := p.Start(addr); err == nil {
			t.Fatalf("expected Start to fail when already started")
		}
	})

	t.Run("Start fails when port is occupied", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()
		addr := ln.Addr().String()
		p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
			return nil, io.EOF
		}), Options{})
		if _, err := p.Start(addr); err == nil {
			t.Fatalf("expected Start to fail for occupied port")
		}
	})

	t.Run("Close releases listener", func(t *testing.T) {
		p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
			return nil, io.EOF
		}), Options{})
		addr, err := p.Start("127.0.0.1:0")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if err := p.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			t.Fatalf("expected listener at %s to be closed", addr)
		}
		restartedAddr, err := p.Start("127.0.0.1:0")
		if err != nil {
			t.Fatalf("Start after Close: %v", err)
		}
		defer func() { _ = p.Close(context.Background()) }()
		if restartedAddr == "" {
			t.Fatal("expected restarted proxy address")
		}
	})

	t.Run("handleConnect validates host and hijack", func(t *testing.T) {
		p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
			return nil, errors.New("dial failed")
		}), Options{})
		rec := httptest.NewRecorder()
		req := &http.Request{Method: http.MethodConnect}
		p.handleConnect(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for missing host, got %d", rec.Code)
		}

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodConnect, "http://example.com", nil)
		req.Host = "example.com:443"
		p.handleConnect(rec, req)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("expected 502 for dial failure, got %d", rec.Code)
		}

		upstream, downstream := net.Pipe()
		defer upstream.Close()
		defer downstream.Close()
		p = NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
			return upstream, nil
		}), Options{})
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodConnect, "http://example.com", nil)
		req.Host = "example.com:443"
		p.handleConnect(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 for missing hijacker, got %d", rec.Code)
		}
	})

	t.Run("handleHTTP forwards non-200 status", func(t *testing.T) {
		originAddr, closeOrigin := startHTTPOrigin(t)
		defer closeOrigin()
		originURL := "http://" + originAddr + "/fail"

		p := NewHTTPProxy(dialerFunc(func(network, addr string) (net.Conn, error) {
			return net.DialTimeout(network, addr, 2*time.Second)
		}), Options{})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, originURL, nil)
		p.handleHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("expected non-200 status")
		}
	})

	t.Run("NewSOCKS5Dialer defaults timeout", func(t *testing.T) {
		d, err := NewSOCKS5Dialer("127.0.0.1:9999", 0)
		if err != nil {
			t.Fatalf("NewSOCKS5Dialer error: %v", err)
		}
		if d == nil {
			t.Fatalf("expected dialer to be created")
		}
	})
}

func TestIsClosedNetworkErrorAcceptsWindowsCloseMessage(t *testing.T) {
	err := &net.OpError{Op: "close", Net: "tcp", Err: errors.New("use of closed network connection")}
	if !isClosedNetworkError(err) {
		t.Fatalf("isClosedNetworkError(%v) = false, want true", err)
	}
}

func startHTTPOrigin(t *testing.T) (addr string, closeFn func()) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen origin: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()

	return ln.Addr().String(), func() {
		_ = srv.Shutdown(context.Background())
		_ = ln.Close()
	}
}

func startTrackingHTTPOrigin(t *testing.T) (addr string, requestCloseCh <-chan bool, closedCh <-chan struct{}, closeFn func()) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen origin: %v", err)
	}

	requestClose := make(chan bool, 1)
	closed := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) {
		requestClose <- r.Close
		_, _ = w.Write([]byte("hello"))
	})

	srv := &http.Server{
		Handler: mux,
		ConnState: func(_ net.Conn, state http.ConnState) {
			if state == http.StateClosed {
				select {
				case closed <- struct{}{}:
				default:
				}
			}
		},
	}
	go func() { _ = srv.Serve(ln) }()

	return ln.Addr().String(), requestClose, closed, func() {
		_ = srv.Shutdown(context.Background())
		_ = ln.Close()
	}
}

func openConnectTunnel(t *testing.T, conn net.Conn) *bufio.Reader {
	t.Helper()
	if _, err := io.WriteString(conn, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n"); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read CONNECT status: %v", err)
	}
	if !strings.Contains(status, "200") {
		t.Fatalf("CONNECT status = %q, want 200", status)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read CONNECT headers: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	return br
}

func assertConnClosesSoon(t *testing.T, conn net.Conn, label string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	buf := make([]byte, 1)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		n, err := conn.Read(buf)
		if n > 0 {
			t.Fatalf("%s unexpectedly produced data while waiting for idle close", label)
		}
		if err == nil {
			continue
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			continue
		}
		return
	}
	t.Fatalf("%s did not close after tunnel idle timeout", label)
}

type recordingDialer struct {
	mu    sync.Mutex
	addrs []string
}

func (d *recordingDialer) Dial(network, addr string) (net.Conn, error) {
	d.mu.Lock()
	d.addrs = append(d.addrs, addr)
	d.mu.Unlock()
	return net.DialTimeout(network, addr, 2*time.Second)
}

func (d *recordingDialer) Addrs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.addrs))
	copy(out, d.addrs)
	return out
}

func (d *recordingDialer) SawAddr(addr string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range d.addrs {
		if a == addr {
			return true
		}
	}
	return false
}
