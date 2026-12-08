// Package fakemodel serves scripted OpenAI streams to local test clients.
package fakemodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxBody               = 4 << 20
	maxSteps              = 1024
	maxRequests           = 10_000
	maxRecordedBytes      = 64 << 20
	maxRequestHeaderBytes = 64 << 10
	modelHeaderTimeout    = 10 * time.Second
)

type Step interface{ step() }
type Text string
type ToolCall struct{ Name, Arguments string }
type Delay time.Duration
type StreamError string

func (Text) step()        {}
func (ToolCall) step()    {}
func (Delay) step()       {}
func (StreamError) step() {}

type Reply struct {
	PromptToken string // selects a queued reply when concurrent requests can arrive in either order
	Steps       []Step
	Status      int
	Error       string
	RetryAfter  int // seconds
	ChatUsage   ChatUsage
}

type ChatUsage struct{ Input, Output int }

type Request struct {
	At   time.Time
	Path string
	Body string
}

type Server struct {
	http          *httptest.Server
	mu            sync.Mutex
	queue         []Reply
	requests      []Request
	recordedBytes int
	active        int
	changed       chan struct{}
	title         *titleScript
}

type titleScript struct {
	reply   Reply
	request Request
	count   int
}

// SetTitleReply gives isolated title requests their own script.
func (s *Server) SetTitleReply(reply Reply) error {
	if err := validateReply(reply); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.title != nil {
		return errors.New("fake model title reply already set")
	}
	reply.Steps = append([]Step(nil), reply.Steps...)
	s.title = &titleScript{reply: reply}
	return nil
}

func (s *Server) TitleRequest() (Request, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.title == nil {
		return Request{}, 0
	}
	return s.title.request, s.title.count
}

func (s *Server) takeTitle(r Request) (Reply, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.title == nil {
		s.active++
		return Reply{Steps: []Step{Text("{}")}}, 1, true
	}
	if s.title.count < maxRequests {
		s.title.count++
	}
	if s.title.count != 1 {
		return Reply{}, s.title.count, false
	}
	s.title.request = r
	s.active++
	return s.title.reply, 1, true
}

// New starts the listener and installs the initial script. Invalid fixtures panic.
func New(replies ...Reply) *Server {
	s := &Server{changed: make(chan struct{})}
	if err := s.Enqueue(replies...); err != nil {
		panic(err)
	}
	s.http = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	s.http.Config.MaxHeaderBytes = maxRequestHeaderBytes
	s.http.Config.ReadHeaderTimeout = modelHeaderTimeout
	s.http.Start()
	return s
}

// URL returns the OpenAI base URL, including /v1.
func (s *Server) URL() string { return s.http.URL + "/v1" }

func (s *Server) Close() {
	s.http.CloseClientConnections()
	s.http.Close()
}

func (s *Server) Enqueue(replies ...Reply) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(replies) > maxRequests-len(s.queue)-len(s.requests) {
		return errors.New("fake model script exceeds request limit")
	}
	for _, r := range replies {
		if err := validateReply(r); err != nil {
			return err
		}
	}
	for _, r := range replies {
		r.Steps = append([]Step(nil), r.Steps...)
		s.queue = append(s.queue, r)
	}
	return nil
}

func validateReply(r Reply) error {
	if len(r.Steps) > maxSteps || !validStatus(r.Status) || r.RetryAfter < 0 || len(r.Error) > maxBody || r.ChatUsage.Input < 0 || r.ChatUsage.Output < 0 {
		return errors.New("invalid fake model reply")
	}
	if r.Status != 0 && len(r.Steps) > 0 {
		return errors.New("HTTP errors cannot include stream steps")
	}
	size := len(r.Error)
	for i, step := range r.Steps {
		n, err := stepSize(step)
		if err != nil {
			return err
		}
		if _, terminal := step.(StreamError); terminal && i < len(r.Steps)-1 {
			return errors.New("stream error must be the final step")
		}
		size += n
		if size > maxBody {
			return errors.New("fake model reply exceeds size limit")
		}
	}
	return nil
}

func validStatus(status int) bool { return status == 0 || (status >= 400 && status <= 599) }

func stepSize(step Step) (int, error) {
	switch st := step.(type) {
	case Text:
		return len(st), nil
	case StreamError:
		return len(st), nil
	case ToolCall:
		if st.Name != "" && json.Valid([]byte(st.Arguments)) {
			return len(st.Name) + len(st.Arguments), nil
		}
		return 0, errors.New("invalid fake model tool call")
	case *Barrier:
		if st != nil && st.reached != nil {
			return 0, nil
		}
		return 0, errors.New("uninitialized fake model barrier")
	case Delay:
		if st > 0 {
			return 0, nil
		}
		return 0, errors.New("fake model delay must be positive")
	default:
		return 0, errors.New("unknown fake model step")
	}
}

func (s *Server) InFlight() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

// RequestTimes returns the arrival times in script order.
func (s *Server) RequestTimes() []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := make([]time.Time, len(s.requests))
	for i, request := range s.requests {
		at[i] = request.At
	}
	return at
}

// WaitRequest returns the recorded request at the one-based sequence number.
func (s *Server) WaitRequest(ctx context.Context, seq int) (Request, bool) {
	if seq < 1 || seq > maxRequests {
		return Request{}, false
	}
	for {
		s.mu.Lock()
		if seq <= len(s.requests) {
			r := s.requests[seq-1]
			s.mu.Unlock()
			return r, true
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return Request{}, false
		case <-changed:
		}
	}
}

func (s *Server) take(r Request) (Reply, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests) == maxRequests || len(r.Body) > maxRecordedBytes-s.recordedBytes {
		return Reply{}, 0, false
	}
	s.requests = append(s.requests, r)
	s.recordedBytes += len(r.Body)
	close(s.changed)
	s.changed = make(chan struct{})
	i := slices.IndexFunc(s.queue, func(reply Reply) bool {
		return reply.PromptToken == "" || strings.Contains(r.Body, reply.PromptToken)
	})
	if i == -1 {
		return Reply{}, len(s.requests), false
	}
	reply := s.queue[i]
	if i == 0 {
		s.queue[0] = Reply{}
		s.queue = s.queue[1:]
	} else {
		s.queue = slices.Delete(s.queue, i, i+1)
	}
	s.active++
	return reply, len(s.requests), true
}

type fields = map[string]any

type modelInput struct {
	Model    string
	Stream   bool
	Messages []struct {
		Role    string
		Content json.RawMessage
	}
}

func (in modelInput) isTitle() bool {
	if len(in.Messages) != 1 || in.Messages[0].Role != "user" {
		return false
	}
	var prompt string
	return json.Unmarshal(in.Messages[0].Content, &prompt) == nil &&
		strings.HasPrefix(prompt, "Generate a short chat title in the user's language")
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	kind, ok := routes(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var input modelInput
	if err := json.Unmarshal(body, &input); err != nil || !input.Stream || input.Model == "" {
		writeError(w, http.StatusBadRequest, "expected a streaming request with a model")
		return
	}
	take := s.take
	if input.isTitle() {
		take = s.takeTitle
	}
	reply, seq, ok := take(Request{At: time.Now(), Path: r.URL.Path, Body: string(body)})
	if !ok {
		writeError(w, http.StatusInternalServerError, "no scripted reply or request log limit reached")
		return
	}
	defer func() { s.mu.Lock(); s.active--; s.mu.Unlock() }()
	if reply.Status != 0 {
		if reply.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(reply.RetryAfter))
		}
		writeError(w, reply.Status, reply.Error)
		return
	}
	if err := stream(r.Context(), w, kind, seq, input.Model, reply); err != nil && r.Context().Err() == nil {
		panic(http.ErrAbortHandler)
	}
}

type protocol string

const (
	chat      protocol = "chat/completions"
	responses protocol = "responses"
)

func routes(path string) (protocol, bool) {
	switch path {
	case "/v1/chat/completions", "/chat/completions":
		return chat, true
	case "/v1/responses", "/responses":
		return responses, true
	}
	return "", false
}

func writeError(w http.ResponseWriter, status int, message string) {
	if message == "" {
		message = http.StatusText(status)
	}
	code := "server_error"
	if status == http.StatusTooManyRequests {
		code = "rate_limit_exceeded"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(fields{"error": fields{"type": code, "code": code, "message": message}}); err != nil {
		panic(http.ErrAbortHandler)
	}
}

type wire interface {
	begin() error
	text(Text) error
	tool(ToolCall) error
	fail(StreamError) error
	end() error
}

func stream(ctx context.Context, w http.ResponseWriter, kind protocol, seq int, model string, reply Reply) error {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	var out wire = &chatWire{w: w, id: fmt.Sprintf("chatcmpl-%d", seq), model: model, usage: reply.ChatUsage}
	if kind == responses {
		out = &responsesWire{w: w, id: fmt.Sprintf("resp_%d", seq), model: model, items: []fields{}}
	}
	if err := out.begin(); err != nil {
		return err
	}
	for _, step := range reply.Steps {
		var err error
		switch st := step.(type) {
		case Text:
			err = out.text(st)
		case ToolCall:
			err = out.tool(st)
		case *Barrier:
			err = st.pause(ctx)
		case Delay:
			err = pauseFor(ctx, time.Duration(st))
		case StreamError:
			return out.fail(st)
		}
		if err != nil {
			return err
		}
	}
	return out.end()
}

func pauseFor(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
