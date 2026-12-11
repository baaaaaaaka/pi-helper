package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/stack"
)

const (
	graphFailureWindow = time.Minute
	graphRetryMax      = 5 * time.Minute
	graphProbeTimeout  = 30 * time.Second
	graphProbeURL      = "https://graph.microsoft.com/v1.0/me"
	oauthProbeURL      = "https://login.microsoftonline.com/common/v2.0/.well-known/openid-configuration"
)

type graphConnectError struct{ status int }

func (e graphConnectError) Error() string { return http.StatusText(e.status) }

func graphGatewayFailure(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

type graphKind int

const (
	graphKindAPI graphKind = iota
	graphKindAuth
	graphKindCount
)

type graphLease struct {
	transport http.RoundTripper
	proxyURL  string
	close     func(context.Context) error
}

func closeIdle(rt http.RoundTripper) {
	if c, ok := rt.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

func (l graphLease) shutdown(ctx context.Context) error {
	closeIdle(l.transport)
	if l.close != nil {
		return l.close(ctx)
	}
	return nil
}

type graphRoute struct {
	lease    graphLease
	inFlight int
	drained  chan struct{}
}

type graphRecovery struct {
	mu        sync.Mutex
	route     *graphRoute
	failing   [graphKindCount]time.Time
	confirmed [graphKindCount]bool
	next      time.Time
	backoff   time.Duration
	wake      chan struct{}
	done      chan struct{}
	cancel    context.CancelFunc
	now       func() time.Time
	window    time.Duration
	start     func(context.Context) (graphLease, error)
	probe     func(context.Context, *http.Client, graphKind) error
	log       io.Writer
}

func newGraphRecovery(ctx context.Context, initial graphLease,
	start func(context.Context) (graphLease, error),
	probe func(context.Context, *http.Client, graphKind) error,
	now func() time.Time, window time.Duration, log io.Writer) *graphRecovery {
	runCtx, cancel := context.WithCancel(ctx)
	r := &graphRecovery{
		route:  &graphRoute{lease: initial},
		wake:   make(chan struct{}, 1),
		done:   make(chan struct{}),
		cancel: cancel,
		now:    now,
		window: window,
		start:  start,
		probe:  probe,
		log:    log,
	}
	go r.run(runCtx)
	return r
}

func (r *graphRecovery) close() error {
	r.cancel()
	<-r.done
	closeCtx, cancel := context.WithTimeout(context.Background(), closeLimit)
	defer cancel()
	return r.route.lease.shutdown(closeCtx)
}

func (r *graphRecovery) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	route := r.route
	route.inFlight++
	r.mu.Unlock()

	resp, err := route.lease.transport.RoundTrip(req)
	if kind, ok := observeKind(req); ok {
		if isGraphTransportFailure(err) {
			closeIdle(route.lease.transport)
		}
		r.observe(route, kind, req.Method, resp, err)
	}
	if err != nil || resp == nil || resp.Body == nil || resp.Body == http.NoBody {
		r.release(route)
		return resp, err
	}
	resp.Body = &graphResponseBody{ReadCloser: resp.Body, release: func() { r.release(route) }}
	return resp, nil
}

func observeKind(req *http.Request) (graphKind, bool) {
	if strings.EqualFold(req.URL.Hostname(), "graph.microsoft.com") {
		return graphKindAPI, true
	}
	if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/oauth2/v2.0/token") {
		return graphKindAuth, true
	}
	return 0, false
}

func isGraphTransportFailure(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var connect graphConnectError
	var network net.Error
	return errors.As(err, &connect) || errors.As(err, &network) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

type graphResponseBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *graphResponseBody) Close() error {
	defer b.once.Do(b.release)
	return b.ReadCloser.Close()
}

func (r *graphRecovery) release(route *graphRoute) {
	r.mu.Lock()
	defer r.mu.Unlock()
	route.inFlight--
	if route.inFlight == 0 && route.drained != nil {
		close(route.drained)
	}
}

func (r *graphRecovery) observe(route *graphRoute, kind graphKind, method string, resp *http.Response, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	statusFail := resp != nil && graphGatewayFailure(resp.StatusCode) && (kind == graphKindAuth || method == http.MethodGet)
	failed := statusFail || isGraphTransportFailure(err)

	r.mu.Lock()
	defer r.mu.Unlock()
	if route != r.route {
		return
	}
	if !failed {
		r.failing[kind], r.confirmed[kind] = time.Time{}, false
		if r.failing == [graphKindCount]time.Time{} {
			r.next, r.backoff = time.Time{}, 0
		}
		return
	}
	now := r.now()
	if r.failing[kind].IsZero() {
		r.failing[kind] = now
		return
	}
	if now.Sub(r.failing[kind]) >= r.window {
		r.confirmed[kind] = true
	}
	if r.confirmed[kind] && !now.Before(r.next) {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

func (r *graphRecovery) run(ctx context.Context) {
	defer close(r.done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
			r.recover(ctx)
		}
	}
}

func (r *graphRecovery) pendingKind(now time.Time) (graphKind, time.Time, bool) {
	for k := graphKindAuth; k >= graphKindAPI; k-- {
		if r.confirmed[k] && !now.Before(r.next) {
			return k, r.failing[k], true
		}
	}
	return 0, time.Time{}, false
}

func (r *graphRecovery) recover(ctx context.Context) {
	r.mu.Lock()
	kind, failure, ok := r.pendingKind(r.now())
	r.mu.Unlock()
	if ctx.Err() != nil || !ok {
		return
	}

	candidate, err := r.startAndProbe(ctx, kind)
	old := r.commitRecovery(ctx, kind, failure, candidate, err)
	if old == nil {
		return
	}
	select {
	case <-old.drained:
	case <-ctx.Done():
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), closeLimit)
	defer cancel()
	_ = old.lease.shutdown(closeCtx)
}

func (r *graphRecovery) startAndProbe(ctx context.Context, kind graphKind) (graphLease, error) {
	startCtx, cancelStart := context.WithTimeout(ctx, graphProbeTimeout)
	candidate, err := r.start(startCtx)
	cancelStart()
	if err != nil {
		return graphLease{}, err
	}
	probeCtx, cancelProbe := context.WithTimeout(ctx, graphProbeTimeout)
	err = r.probe(probeCtx, &http.Client{Transport: candidate.transport}, kind)
	cancelProbe()
	if err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), closeLimit)
		defer cancel()
		_ = candidate.shutdown(closeCtx)
		return graphLease{}, err
	}
	return candidate, nil
}

func (r *graphRecovery) commitRecovery(ctx context.Context, kind graphKind, failure time.Time, candidate graphLease, err error) *graphRoute {
	r.mu.Lock()
	if err != nil || ctx.Err() != nil || r.failing[kind] != failure {
		retry := err != nil && ctx.Err() == nil && r.failing[kind] == failure
		if retry {
			r.backoff = min(graphRetryMax, max(r.window, 2*r.backoff))
			r.next = r.now().Add(r.backoff)
		}
		delay := r.backoff
		r.mu.Unlock()
		closeCtx, cancel := context.WithTimeout(context.Background(), closeLimit)
		defer cancel()
		_ = candidate.shutdown(closeCtx)
		if retry && r.log != nil {
			_, _ = fmt.Fprintf(r.log, "Teams Graph proxy: replacement unavailable; retry in %s if failures continue\n", delay)
		}
		return nil
	}
	old := r.route
	old.drained = make(chan struct{})
	if old.inFlight == 0 {
		close(old.drained)
	}
	r.route = &graphRoute{lease: candidate}
	r.failing, r.confirmed = [graphKindCount]time.Time{}, [graphKindCount]bool{}
	r.next, r.backoff = time.Time{}, 0
	r.mu.Unlock()
	if r.log != nil {
		_, _ = fmt.Fprintf(r.log, "Teams Graph proxy: switched to a validated route\n")
	}
	return old
}

func newGraphProxyTransport(proxyURL string) (*http.Transport, error) {
	u, err := url.Parse(proxyURL)
	if err != nil {
		return nil, err
	}
	t := newHTTPTransport()
	t.Proxy = func(req *http.Request) (*url.URL, error) {
		host := req.URL.Hostname()
		ip := net.ParseIP(host)
		if host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return nil, nil
		}
		return u, nil
	}
	t.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, res *http.Response) error {
		if graphGatewayFailure(res.StatusCode) {
			return graphConnectError{status: res.StatusCode}
		}
		return nil
	}
	return t, nil
}

func startGraphProxyLease(ctx context.Context, profile config.Profile) (graphLease, error) {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	id := "pih-graph-" + hex.EncodeToString(raw[:])
	s, err := stack.StartContext(ctx, profile, id, stack.Options{})
	if err != nil {
		return graphLease{}, err
	}
	t, err := newGraphProxyTransport(s.HTTPProxyURL())
	if err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), closeLimit)
		defer cancel()
		_ = s.Close(closeCtx)
		return graphLease{}, err
	}
	return graphLease{transport: t, proxyURL: s.HTTPProxyURL(), close: s.Close}, nil
}

func probeGraphRoute(ctx context.Context, client *http.Client, kind graphKind) error {
	target := graphProbeURL
	if kind == graphKindAuth {
		target = oauthProbeURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode >= http.StatusInternalServerError {
		return fmt.Errorf("graph route probe: HTTP %d", resp.StatusCode)
	}
	return nil
}
