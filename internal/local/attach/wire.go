// Package attach connects a terminal to a local pih-host socket.
package attach

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/baaaaaaaka/pi-helper/internal/hostframe"
)

const (
	maxDimension = 1000
	maxEvents    = 64
	maxBuffered  = 2 * 1024 * 1024
)

var ErrSlow = errors.New("terminal output exceeded buffer limit")

type Size struct {
	Columns int `json:"columns"`
	Rows    int `json:"rows"`
}

func (s Size) Valid() bool {
	return s.Columns >= 1 && s.Columns <= maxDimension && s.Rows >= 1 && s.Rows <= maxDimension
}

type Endpoint struct {
	Path, Token string
	Target      SessionTarget
}

type SessionTarget struct {
	Path string `json:"path"`
	ID   string `json:"id"`
}

type request struct {
	ID          string            `json:"id"`
	Type        string            `json:"type"`
	Token       string            `json:"token,omitempty"`
	Columns     int               `json:"columns,omitempty"`
	Rows        int               `json:"rows,omitempty"`
	Data        string            `json:"data,omitempty"`
	QueryID     int64             `json:"queryId,omitempty"`
	Target      *SessionTarget    `json:"target,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
}

type event struct {
	Type    string
	ID      string
	Data    string
	Error   string
	Reason  Reason
	QueryID int64
	Result  json.RawMessage
}

type Session struct {
	conn      net.Conn
	reader    *bufio.Reader
	mu        sync.Mutex
	seq       uint64
	prelude   []event
	done      chan struct{}
	closeOnce sync.Once
	closeErr  error
	relayed   atomic.Bool
}

// Open authenticates and attaches. It retains terminal events that precede the
// attach acknowledgement so the first frame can be rendered in wire order.
func Open(ctx context.Context, endpoint Endpoint, size Size) (*Session, error) {
	conn, err := hostframe.Dial(ctx, endpoint.Path, endpoint.Token)
	if err != nil {
		return nil, err
	}
	return connect(ctx, conn, endpoint, size)
}

func connect(ctx context.Context, conn net.Conn, endpoint Endpoint, size Size) (*Session, error) {
	s := &Session{conn: conn, reader: bufio.NewReader(conn), done: make(chan struct{})}
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	if !size.Valid() || endpoint.Token == "" {
		return nil, errors.Join(errors.New("invalid terminal size or empty host token"), s.Close())
	}
	if err := s.handshake(endpoint, size); err != nil {
		return nil, errors.Join(err, ctx.Err(), s.Close())
	}
	if !stop() && ctx.Err() != nil {
		return nil, errors.Join(ctx.Err(), s.Close())
	}
	return s, nil
}

func terminalEnvironment(getenv func(string) string) map[string]string {
	const maxEnvValue = 128
	environment := make(map[string]string)
	for _, key := range [...]string{"TERM", "COLORTERM", "TERM_PROGRAM", "TERMINAL_EMULATOR", "ORCA_IMAGE_PROTOCOL"} {
		value := getenv(key)
		if value != "" && len(value) <= maxEnvValue && printable(value) {
			environment[key] = value
		}
	}
	for _, key := range [...]string{"TMUX", "KITTY_WINDOW_ID", "GHOSTTY_RESOURCES_DIR", "WEZTERM_PANE",
		"WARP_SESSION_ID", "WARP_TERMINAL_SESSION_UUID", "ITERM_SESSION_ID", "WT_SESSION", "ALACRITTY_WINDOW_ID"} {
		if getenv(key) != "" {
			environment[key] = "1"
		}
	}
	return environment
}

func printable(value string) bool {
	for _, ch := range value {
		if ch < ' ' || ch > '~' {
			return false
		}
	}
	return true
}

func (s *Session) handshake(endpoint Endpoint, size Size) error {
	hello, err := s.exchange(request{Type: "hello", Token: endpoint.Token})
	if err != nil {
		return err
	}
	start := request{
		Type:        "attach",
		Columns:     size.Columns,
		Rows:        size.Rows,
		Environment: terminalEnvironment(os.Getenv),
	}
	if endpoint.Target != (SessionTarget{}) {
		var reply struct{ Target SessionTarget }
		if err := json.Unmarshal(hello.Result, &reply); err != nil {
			return err
		}
		if reply.Target != endpoint.Target {
			return errors.New("Pi host changed sessions before terminal attach")
		}
		start.Target = &endpoint.Target
	}
	_, err = s.exchange(start)
	return err
}

func (s *Session) exchange(q request) (event, error) {
	id, err := s.send(q)
	if err != nil {
		return event{}, err
	}
	total := 0
	for i := 0; i < maxEvents; i++ {
		ev, err := s.read()
		if err != nil {
			return event{}, err
		}
		if ev.Type == "response" && ev.ID == id {
			return ev, ev.responseError()
		}
		if ev.terminal() {
			total += len(ev.Data)
			if total > maxBuffered {
				return event{}, ErrSlow
			}
			s.prelude = append(s.prelude, ev)
		}
	}
	return event{}, errors.New("missing host acknowledgement")
}

func (ev event) responseError() error {
	if ev.Error == "" {
		return nil
	}
	return fmt.Errorf("host request %s: %s", ev.ID, ev.Error)
}

func (ev event) terminal() bool {
	switch ev.Type {
	case "terminal_output", "terminal_query", "frame_ready", "terminal_closed":
		return true
	}
	return false
}

func (s *Session) send(q request) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	q.ID = strconv.FormatUint(s.seq, 10)
	err := hostframe.Write(s.conn, q)
	return q.ID, err
}

func (s *Session) read() (event, error) {
	return hostframe.Read[event](s.reader)
}

func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.conn.Close()
		close(s.done)
	})
	return s.closeErr
}
