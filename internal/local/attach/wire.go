// Package attach connects a terminal to a local pih-host socket.
package attach

import (
	"bufio"
	"context"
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
	Path  string
	Token string
}

type request struct {
	ID          string            `json:"id"`
	Type        string            `json:"type"`
	Token       string            `json:"token,omitempty"`
	Columns     int               `json:"columns,omitempty"`
	Rows        int               `json:"rows,omitempty"`
	Data        string            `json:"data,omitempty"`
	QueryID     int64             `json:"queryId,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
}

type event struct {
	Type    string
	ID      string
	Data    string
	Error   string
	Reason  Reason
	QueryID int64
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
	return connect(ctx, conn, endpoint.Token, size)
}

func connect(ctx context.Context, conn net.Conn, token string, size Size) (*Session, error) {
	s := &Session{conn: conn, reader: bufio.NewReader(conn), done: make(chan struct{})}
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	if !size.Valid() || token == "" {
		return nil, errors.Join(errors.New("invalid terminal size or empty host token"), s.Close())
	}
	if err := s.exchange(request{Type: "hello", Token: token}); err != nil {
		return nil, errors.Join(err, ctx.Err(), s.Close())
	}
	if err := s.exchange(request{Type: "attach", Columns: size.Columns, Rows: size.Rows, Environment: terminalEnvironment(os.Getenv)}); err != nil {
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

func (s *Session) exchange(q request) error {
	id, err := s.send(q)
	if err != nil {
		return err
	}
	total := 0
	for i := 0; i < maxEvents; i++ {
		ev, err := s.read()
		if err != nil {
			return err
		}
		if ev.Type == "response" && ev.ID == id {
			return ev.responseError()
		}
		if ev.terminal() {
			total += len(ev.Data)
			if total > maxBuffered {
				return ErrSlow
			}
			s.prelude = append(s.prelude, ev)
		}
	}
	return errors.New("missing host acknowledgement")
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
