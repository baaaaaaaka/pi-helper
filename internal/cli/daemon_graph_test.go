package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type spyRoundTripper struct {
	fn        func(*http.Request) (*http.Response, error)
	closedIdl atomic.Int32
}

func (s *spyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return s.fn(req) }
func (s *spyRoundTripper) CloseIdleConnections()                               { s.closedIdl.Add(1) }

func okResp(status int) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("{}"))}
}

func TestNewHTTPTransportEnablesHTTP2HealthChecks(t *testing.T) {
	tr := newHTTPTransport()
	if tr.HTTP2 == nil || tr.HTTP2.SendPingTimeout <= 0 || tr.HTTP2.PingTimeout <= 0 {
		t.Fatalf("HTTP2 config = %+v, want positive SendPingTimeout and PingTimeout", tr.HTTP2)
	}
}

func TestGraphProxyTransportClassifiesGatewayCONNECTError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	tr, err := newGraphProxyTransport(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://graph.microsoft.com/v1.0/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tr.RoundTrip(req)
	var ce graphConnectError
	if !errors.As(err, &ce) || ce.status != http.StatusBadGateway {
		t.Fatalf("CONNECT 502 err = %v, want graphConnectError(502)", err)
	}
}

type signalWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	needle string
	once   sync.Once
	hit    chan struct{}
}

func (w *signalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	matched := strings.Contains(w.buf.String(), w.needle)
	w.mu.Unlock()
	if matched {
		w.once.Do(func() { close(w.hit) })
	}
	return n, err
}

func TestGraphRecoverySwitchesAfterSustainedOutageAndDrainsOldRoute(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 10, 8, 9, 38, 0, time.UTC)
	getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	advance := func(d time.Duration) { clockMu.Lock(); now = now.Add(d); clockMu.Unlock() }

	inFlightEntered := make(chan struct{})
	releaseInFlight := make(chan struct{})
	oldClosed := make(chan struct{})
	switched := &signalWriter{needle: "switched to a validated route", hit: make(chan struct{})}

	oldRT := &spyRoundTripper{fn: func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("X-Hold") == "1" {
			close(inFlightEntered)
			<-releaseInFlight
			return okResp(http.StatusOK), nil
		}
		return nil, context.DeadlineExceeded
	}}
	newRT := &spyRoundTripper{fn: func(*http.Request) (*http.Response, error) {
		return okResp(http.StatusOK), nil
	}}
	newClosed := atomic.Bool{}

	rec := newGraphRecovery(t.Context(),
		graphLease{transport: oldRT, proxyURL: "http://old", close: func(context.Context) error { close(oldClosed); return nil }},
		func(context.Context) (graphLease, error) {
			return graphLease{transport: newRT, proxyURL: "http://new", close: func(context.Context) error { newClosed.Store(true); return nil }}, nil
		},
		func(_ context.Context, client *http.Client, kind graphKind) error {
			if kind != graphKindAPI {
				t.Errorf("probe kind = %v, want API", kind)
			}
			req, _ := http.NewRequest(http.MethodGet, graphProbeURL, nil)
			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			_ = resp.Body.Close()
			return nil
		},
		getNow, time.Minute, switched,
	)
	var closeOnce sync.Once
	closeRec := func() {
		closeOnce.Do(func() {
			if err := rec.close(); err != nil {
				t.Errorf("close recovery: %v", err)
			}
		})
	}
	t.Cleanup(closeRec)

	// Hold an in-flight request on the old route so we verify draining.
	holdDone := make(chan error, 1)
	go func() {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://graph.microsoft.com/v1.0/hold", nil)
		req.Header.Set("X-Hold", "1")
		resp, err := rec.RoundTrip(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		holdDone <- err
	}()
	<-inFlightEntered

	// First timeout starts the failure window and clears idle connections; POST is not replayed.
	postReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://graph.microsoft.com/v1.0/chats/1/messages", nil)
	if _, err := rec.RoundTrip(postReq); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first POST err = %v, want DeadlineExceeded", err)
	}
	if oldRT.closedIdl.Load() == 0 {
		t.Fatal("transport failure did not close idle connections")
	}

	// Past the failure window, a second failure triggers replacement.
	advance(time.Minute)
	getReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://graph.microsoft.com/v1.0/me", nil)
	if _, err := rec.RoundTrip(getReq); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second GET err = %v, want DeadlineExceeded", err)
	}
	<-switched.hit

	// New requests now hit newRT while oldRT waits to drain.
	resp, err := rec.RoundTrip(getReq)
	if err != nil {
		t.Fatalf("request after switch failed: %v", err)
	}
	_ = resp.Body.Close()
	select {
	case <-oldClosed:
		t.Fatal("old route closed while an in-flight request was still running")
	default:
	}

	close(releaseInFlight)
	if err := <-holdDone; err != nil {
		t.Fatalf("held request err = %v", err)
	}
	<-oldClosed
	closeRec()
	if !newClosed.Load() {
		t.Fatal("replacement route was not closed when recovery shut down")
	}
}

type countWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	needle string
	hits   chan struct{}
}

func (w *countWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	before := strings.Count(w.buf.String(), w.needle)
	n, err := w.buf.Write(p)
	after := strings.Count(w.buf.String(), w.needle)
	w.mu.Unlock()
	for i := before; i < after; i++ {
		w.hits <- struct{}{}
	}
	return n, err
}

func TestGraphRecoveryBacksOffWhenProbeFails(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 10, 8, 9, 38, 0, time.UTC)
	getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	advance := func(d time.Duration) { clockMu.Lock(); now = now.Add(d); clockMu.Unlock() }

	var attempts atomic.Int32
	logged := &countWriter{needle: "replacement unavailable", hits: make(chan struct{}, 4)}
	oldRT := &spyRoundTripper{fn: func(*http.Request) (*http.Response, error) {
		return nil, graphConnectError{status: http.StatusBadGateway}
	}}
	rec := newGraphRecovery(t.Context(),
		graphLease{transport: oldRT},
		func(context.Context) (graphLease, error) { return graphLease{transport: oldRT}, nil },
		func(context.Context, *http.Client, graphKind) error {
			attempts.Add(1)
			return errors.New("still down")
		},
		getNow, time.Minute, logged,
	)
	defer func() { _ = rec.close() }()

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://graph.microsoft.com/v1.0/me", nil)
	_, _ = rec.RoundTrip(req)
	advance(time.Minute)
	_, _ = rec.RoundTrip(req)
	<-logged.hits
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1", got)
	}
	// Within the backoff window, further failures must not trigger another attempt.
	advance(30 * time.Second)
	_, _ = rec.RoundTrip(req)
	// Past the backoff window (1m), the next failure retries.
	advance(31 * time.Second)
	_, _ = rec.RoundTrip(req)
	<-logged.hits
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
}
