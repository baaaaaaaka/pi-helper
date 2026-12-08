package fakegraph

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

const TenantID = "e2e00000-0000-4000-8000-00000000te57"

const (
	// HeaderOriginalHost, HeaderOriginalScheme and HeaderInstance are set by
	// pih's test seam on
	// every request it redirects here: the host and scheme production would
	// have used, and the instance tag.
	HeaderOriginalHost   = testseam.HeaderOriginalHost
	HeaderOriginalScheme = testseam.HeaderOriginalScheme
	HeaderInstance       = testseam.HeaderInstance

	graphHost = "graph.microsoft.com"
	loginHost = "login.microsoftonline.com"

	// maxRequestBody fits one upload-session fragment (< 60 MiB).
	maxRequestBody = 64 << 20
	// maxMessageContentBytes approximates the documented Teams limit for a
	// chat message body (~100 KB of HTML).
	maxMessageContentBytes = 102289
	maxGraphRequests       = 200_000
	maxGraphInFlight       = 128
	maxGraphPayloadBytes   = 1 << 30
	maxRequestLogBody      = 4096
	maxHeaderBytes         = 64 << 10
	graphHeaderTimeout     = 10 * time.Second
	maxFaults              = 2048
	maxTokenLabelBytes     = 256
)

// Options configures a Server.
type Options struct {
	Now             func() time.Time
	Owner           User
	Coworker        User
	DefaultPageSize int
	// MessagePageLimit caps pages in a modified-since message query.
	MessagePageLimit int
	// StripHTMLComments makes the fake drop <!-- … --> from stored HTML,
	// modelling a Teams service that sanitises comments. Off by default
	// because real Teams behaviour is not yet confirmed (CLEANUP-PLAN §8.3b).
	StripHTMLComments bool
	// PreviewLag delays lastMessagePreview on GET /me/chats: a message
	// becomes the preview (and moves its chat in
	// $orderby=lastMessagePreview/createdDateTime desc) only PreviewLag after
	// it was stored. Zero means immediate. See FIDELITY.md A9.
	PreviewLag time.Duration
}

// Server is the fake Graph + login service.
type Server struct {
	opts Options
	ts   *httptest.Server

	mu             sync.Mutex
	users          map[string]User
	chats          map[string]*Chat
	chatOrder      []string
	meetings       map[string]*Meeting
	meetingByExt   map[string]string
	lastStamp      time.Time
	seq            int64
	idCounter      int
	requests       []Request
	requestChanged chan struct{}
	violations     []Violation
	blocked        []BlockedRequest
	faults         []*FaultHandle
	hosted         map[hostedKey][]byte
	drive          map[string]driveFile
	items          map[string]*driveItem
	driveOrder     []string
	lastFragments  map[string]int
	sessions       map[string]*uploadSession
	workflows      map[string]*workflow
	cards          []WorkflowCard
	accessTokens   map[string]bool
	refreshTokens  map[string]bool
	inflight       int
	payloadBytes   int
	fixtureEntries int
	fixtureBytes   int
	limitReported  bool
}

// New starts a fake server on a loopback listener.
func New(opts Options) *Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Owner.ID == "" {
		opts.Owner = User{ID: "11111111-e2e0-4000-8000-0000000000aa", DisplayName: "E2E Owner", UserPrincipalName: "owner@e2e.example"}
	}
	if opts.Coworker.ID == "" {
		opts.Coworker = User{ID: "22222222-e2e0-4000-8000-0000000000bb", DisplayName: "E2E Coworker", UserPrincipalName: "coworker@e2e.example"}
	}
	if opts.DefaultPageSize <= 0 || opts.DefaultPageSize > maxGraphPageSize {
		opts.DefaultPageSize = 20
	}
	s := &Server{
		opts:          opts,
		users:         map[string]User{opts.Owner.ID: opts.Owner, opts.Coworker.ID: opts.Coworker},
		chats:         map[string]*Chat{},
		meetings:      map[string]*Meeting{},
		meetingByExt:  map[string]string{},
		accessTokens:  map[string]bool{},
		refreshTokens: map[string]bool{},
	}
	s.ts = httptest.NewUnstartedServer(http.HandlerFunc(s.serveHTTP))
	s.ts.Config.ReadHeaderTimeout = graphHeaderTimeout
	s.ts.Config.MaxHeaderBytes = maxHeaderBytes
	s.ts.Start()
	return s
}

// URL is the base URL of the loopback listener.
func (s *Server) URL() string { return s.ts.URL }

// Close stops the listener.
func (s *Server) Close() {
	s.ts.CloseClientConnections()
	s.ts.Close()
}

// Owner returns the signed-in user.
func (s *Server) Owner() User { return s.opts.Owner }

// Coworker returns the second account.
func (s *Server) Coworker() User { return s.opts.Coworker }

// IssueTokens registers a fresh access/refresh token pair.
func (s *Server) IssueTokens(label string) (access string, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.refreshTokens) >= maxGraphRequests+maxFixtureEntries || len(label) > maxTokenLabelBytes {
		panic("fakegraph: token fixture limit reached")
	}
	s.idCounter++
	access = fmt.Sprintf("e2e-access-%s-%d", label, s.idCounter)
	refresh = fmt.Sprintf("e2e-refresh-%s-%d", label, s.idCounter)
	s.accessTokens[access] = true
	s.refreshTokens[refresh] = true
	return access, refresh
}

// RevokeAccessToken forces a client to refresh on its next request.
func (s *Server) RevokeAccessToken(access string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.accessTokens, access)
}

// ---------------------------------------------------------------------------
// HTTP entry point

type response struct {
	status     int
	body       any
	raw        []byte
	rawType    string
	headers    map[string]string
	violation  *Violation
	afterApply func()
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	start := s.opts.Now()
	host := strings.ToLower(r.Header.Get(HeaderOriginalHost))
	if host == "" {
		host = graphHost
	}
	scheme := r.Header.Get(HeaderOriginalScheme)
	if scheme == "" {
		scheme = "https"
	}
	if !knownHost(host) {
		// Anything but the Microsoft endpoints the fake serves is a request
		// the offline sandbox would have refused: recorded, never answered.
		s.RecordBlocked(BlockedRequest{At: start, Instance: r.Header.Get(HeaderInstance), URL: scheme + "://" + host + r.URL.RequestURI()})
		dropConnection(w)
		return
	}
	rec := Request{
		At:       start,
		Instance: r.Header.Get(HeaderInstance),
		Host:     host,
		Method:   r.Method,
		RawPath:  r.URL.RequestURI(),
		Query:    r.URL.RawQuery,
	}
	seq, ok := s.admit(rec)
	if !ok {
		http.Error(w, "fake Graph request limit reached", http.StatusServiceUnavailable)
		return
	}
	rec.Seq = seq
	defer func() {
		s.mu.Lock()
		s.inflight--
		s.mu.Unlock()
	}()

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		s.finish(w, &rec, start, requestReadError(err))
		return
	}
	if !s.chargePayload(len(body)) {
		s.finish(w, &rec, start, response{status: http.StatusServiceUnavailable,
			violation: &Violation{Kind: "fixture-limit", Reason: "fake Graph payload limit reached"}})
		return
	}
	rec.Body = requestLogBody(body)

	route := requestRoute(host, r)
	rec.Path, rec.Route, rec.ChatID = route.path, route.name, route.chatID
	if fault := s.matchFault(rec); fault != nil && s.serveFault(w, r, rec, route, body, fault.fault) {
		return
	}
	s.finish(w, &rec, start, s.dispatch(host, route, r, body, &rec))
}

func (s *Server) admit(rec Request) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seq >= maxGraphRequests || s.inflight >= maxGraphInFlight {
		if !s.limitReported {
			s.limitReported = true
			s.violations = append(s.violations, Violation{At: rec.At, Kind: "fixture-limit", Reason: "fake Graph request limit reached"})
		}
		return 0, false
	}
	s.seq++
	s.inflight++
	return s.seq, true
}

func (s *Server) chargePayload(size int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if size > maxGraphPayloadBytes-s.payloadBytes {
		return false
	}
	s.payloadBytes += size
	return true
}

func requestReadError(err error) response {
	var max *http.MaxBytesError
	status := http.StatusBadRequest
	if errors.As(err, &max) {
		status = http.StatusRequestEntityTooLarge
	}
	return response{status: status, body: graphError("BadRequest", err.Error()),
		violation: &Violation{Kind: "graph-contract", Reason: err.Error()}}
}

func requestLogBody(body []byte) string {
	if len(body) > maxRequestLogBody {
		return string(body[:maxRequestLogBody]) + "…"
	}
	return string(body)
}

func requestRoute(host string, r *http.Request) routeMatch {
	var route routeMatch
	if host == loginHost {
		route = matchLoginRoute(r.Method, r.URL.Path)
	} else if host == SharePointHost {
		route = routeMatch{path: r.URL.Path, name: r.Method + " {uploadUrl}"}
	} else if host == WorkflowHost {
		route = routeMatch{path: r.URL.Path, name: r.Method + " {workflow}"}
	} else {
		route = matchGraphRoute(r.Method, strings.TrimPrefix(r.URL.Path, "/v1.0"))
	}
	return route
}

// Fault injection precedes authentication and validation, like Graph's gateway.
func (s *Server) serveFault(w http.ResponseWriter, r *http.Request, rec Request, route routeMatch, body []byte, f Fault) bool {
	if f.Latency > 0 {
		select {
		case <-time.After(f.Latency):
		case <-r.Context().Done():
		}
	}
	if f.Pause != nil {
		f.Pause(r.Context())
	}
	rec.Fault = f.Name
	switch f.Kind {
	case FaultStatus:
		hdr := map[string]string{}
		if f.RetryAfter > 0 {
			secs := int((f.RetryAfter + time.Second - 1) / time.Second)
			hdr["Retry-After"] = strconv.Itoa(secs)
			rec.RetryAfter = time.Duration(secs) * time.Second
		}
		code := "ServiceUnavailable"
		if f.Status == http.StatusTooManyRequests {
			code = "TooManyRequests"
		}
		s.recordWorkflowFault(rec, body, f.Status)
		s.finish(w, &rec, rec.At, response{status: f.Status, headers: hdr, body: graphError(code, "e2e injected fault "+f.Name)})
		return true
	case FaultDropBeforeAccept:
		s.recordWorkflowFault(rec, body, 0)
		rec.Status = 0
		rec.Outcome = "dropped"
		s.record(rec, rec.At)
		dropConnection(w)
		return true
	case FaultAcceptedLost:
		resp := s.dispatch(rec.Host, route, r, body, &rec)
		rec.Status = resp.status
		rec.Outcome = "dropped"
		if resp.violation != nil {
			s.addViolation(*resp.violation, rec)
		}
		s.record(rec, rec.At)
		dropConnection(w)
		return true
	case FaultAcceptedHold:
		// Apply, then never answer: the client waits until it gives up
		// or its process dies (the harness SIGKILLs it meanwhile).
		resp := s.dispatch(rec.Host, route, r, body, &rec)
		rec.Status = resp.status
		rec.Outcome = "held"
		if resp.violation != nil {
			s.addViolation(*resp.violation, rec)
		}
		s.record(rec, rec.At)
		<-r.Context().Done()
		return true
	case FaultLatency:
		// fall through to normal handling
	}
	return false
}

func (s *Server) dispatch(host string, route routeMatch, r *http.Request, body []byte, rec *Request) response {
	if scheme := r.Header.Get(HeaderOriginalScheme); !validOriginalScheme(scheme) {
		return violationResponse(rec, "graph-contract", "plain "+scheme+" request to "+host+" (Microsoft endpoints are https only)")
	}
	if host == loginHost {
		return s.handleLogin(route, r, body)
	}
	if host == SharePointHost {
		return s.handleUploadURL(r, body, rec)
	}
	if host == WorkflowHost {
		return s.handleWorkflow(r, body, rec)
	}
	if host != graphHost {
		return violationResponse(rec, "unmodeled", "unknown host "+host)
	}
	if route.name == "" {
		return violationResponse(rec, "unmodeled", "no such Graph route in the fake (real Graph may or may not support it)")
	}
	if !strings.HasPrefix(r.URL.Path, "/v1.0/") {
		return violationResponse(rec, "graph-contract", "path is not under /v1.0")
	}
	auth := r.Header.Get("Authorization")
	token := strings.TrimPrefix(auth, "Bearer ")
	s.mu.Lock()
	valid := token != auth && s.accessTokens[token]
	s.mu.Unlock()
	if !valid {
		return response{status: http.StatusUnauthorized, body: graphError("InvalidAuthenticationToken", "Access token is empty or invalid.")}
	}
	if (r.Method == http.MethodPost || r.Method == http.MethodPatch) && len(body) > 0 {
		ct := r.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "application/json") {
			return violationResponse(rec, "graph-contract", "write body Content-Type must be application/json, got "+ct)
		}
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return violationResponse(rec, "graph-contract", "malformed query: "+err.Error())
	}
	return s.handleGraph(route, q, body, rec)
}

func validOriginalScheme(scheme string) bool { return scheme == "" || scheme == "https" }

// knownHost reports whether the fake serves host.
func knownHost(host string) bool {
	switch host {
	case graphHost, loginHost, SharePointHost, WorkflowHost:
		return true
	}
	return false
}

func (s *Server) finish(w http.ResponseWriter, rec *Request, start time.Time, resp response) {
	if resp.violation != nil {
		s.addViolation(*resp.violation, *rec)
	}
	rec.Status = resp.status
	if rec.Outcome == "" {
		switch {
		case resp.violation != nil:
			rec.Outcome = "violation"
		case rec.Fault != "":
			rec.Outcome = "fault"
		case resp.status >= 400:
			rec.Outcome = "error"
		default:
			rec.Outcome = "ok"
		}
	}
	s.record(*rec, start)
	for k, v := range resp.headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("request-id", fmt.Sprintf("e2e-%d", rec.Seq))
	if resp.raw != nil {
		w.Header().Set("Content-Type", resp.rawType)
		w.WriteHeader(resp.status)
		_, _ = w.Write(resp.raw)
		return
	}
	if resp.body == nil {
		w.WriteHeader(resp.status)
		return
	}
	resp.setErrorDate(rec.At)
	data, err := json.Marshal(resp.body)
	if err != nil {
		panic(err)
	}
	w.Header().Set("Content-Type", "application/json; odata.metadata=minimal; charset=utf-8")
	w.WriteHeader(resp.status)
	_, _ = w.Write(data)
}

func (s *Server) record(rec Request, start time.Time) {
	rec.Duration = s.opts.Now().Sub(start)
	s.mu.Lock()
	s.requests = append(s.requests, rec)
	if s.requestChanged != nil {
		close(s.requestChanged)
		s.requestChanged = nil
	}
	s.mu.Unlock()
}

func (s *Server) addViolation(v Violation, rec Request) {
	v.Seq = rec.Seq
	v.At = rec.At
	v.Method = rec.Method
	v.Path = rec.RawPath
	v.Route = rec.Route
	if v.Route == "" {
		v.Route = rec.Method + " " + templatePath(rec.Path)
	}
	s.mu.Lock()
	s.violations = append(s.violations, v)
	s.mu.Unlock()
}

func dropConnection(w http.ResponseWriter) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		panic(http.ErrAbortHandler)
	}
	conn, _, err := hj.Hijack()
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	_ = conn.Close()
}

func (s *Server) matchFault(rec Request) *FaultHandle {
	s.mu.Lock()
	faults := append([]*FaultHandle(nil), s.faults...)
	s.mu.Unlock()
	for _, f := range faults {
		if f.consider(rec) {
			return f
		}
	}
	return nil
}

// AddFault installs an injection rule.
func (s *Server) AddFault(f Fault) *FaultHandle {
	h := &FaultHandle{fault: f}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.faults) >= maxFaults {
		panic("fakegraph: fault limit reached")
	}
	s.faults = append(s.faults, h)
	return h
}

// ClearFaults disarms every rule.
func (s *Server) ClearFaults() {
	s.mu.Lock()
	faults := s.faults
	s.faults = nil
	s.mu.Unlock()
	for _, f := range faults {
		f.Disarm()
	}
}

func violationResponse(rec *Request, kind string, reason string) response {
	return response{
		status:    http.StatusBadRequest,
		body:      graphError("BadRequest", "e2e fake rejected request: "+reason),
		violation: &Violation{Kind: kind, Reason: reason},
	}
}

func graphError(code, message string) map[string]any {
	return map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": message,
			"innerError": map[string]any{
				"request-id": "e2e",
			},
		},
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ---------------------------------------------------------------------------
// Routing

func (r response) setErrorDate(at time.Time) {
	body, _ := r.body.(map[string]any)
	outer, _ := body["error"].(map[string]any)
	if inner, ok := outer["innerError"].(map[string]any); ok {
		inner["date"] = at.UTC().Format(time.RFC3339)
	}
}
