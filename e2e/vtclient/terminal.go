// Package vtclient provides the headless console used by terminal contracts.
package vtclient

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/baaaaaaaka/pi-helper/internal/local/ansi"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const (
	maxInputEvents = 8
	maxInputBytes  = 2 * 1024 * 1024
	maxOutputChunk = 2 * 1024 * 1024
)

type Terminal struct {
	mu               sync.Mutex
	size             attach.Size
	main, alt        screen
	modes            Modes
	frames           uint64
	tail             []byte
	input            chan []byte
	resizes, updates chan struct{}
	unread           []byte // a console has one input reader
}

type Snapshot struct {
	Size        attach.Size
	Lines       []string
	Modes       Modes
	Row, Column int
	Frames      uint64
}

func New(size attach.Size) (*Terminal, error) {
	if !size.Valid() {
		return nil, errors.New("invalid VT dimensions")
	}
	return &Terminal{
		size: size, main: newScreen(size), modes: DefaultModes(),
		input:   make(chan []byte, maxInputEvents),
		resizes: make(chan struct{}, 1), updates: make(chan struct{}, 1),
	}, nil
}

func (t *Terminal) Size() (attach.Size, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.size, nil
}

func (t *Terminal) Resize(size attach.Size) error {
	if !size.Valid() {
		return errors.New("invalid VT dimensions")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.size = size
	t.main.resize(size)
	if t.modes.AlternateScreen {
		t.alt.resize(size)
	}
	notify(t.resizes)
	notify(t.updates)
	return nil
}

func (t *Terminal) Resizes() <-chan struct{} { return t.resizes }
func (t *Terminal) Updates() <-chan struct{} { return t.updates }

func (t *Terminal) Snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.screen()
	lines := make([]string, len(s.lines))
	for i, row := range s.lines {
		lines[i] = lineText(row)
	}
	return Snapshot{
		Size: t.size, Lines: lines, Modes: t.modes, Frames: t.frames,
		Row: s.y, Column: min(s.x, t.size.Columns-1),
	}
}

func (t *Terminal) screen() *screen {
	if t.modes.AlternateScreen {
		return &t.alt
	}
	return &t.main
}

func lineText(row []cell) string {
	var b strings.Builder
	for _, c := range row {
		switch {
		case c.width < 0:
			continue
		case c.text == "":
			b.WriteByte(' ')
		default:
			b.WriteString(c.text)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func (t *Terminal) Send(ctx context.Context, data []byte) error {
	if len(data) == 0 || len(data) > maxInputBytes {
		return errors.New("invalid VT input size")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case t.input <- append([]byte(nil), data...):
		return nil
	}
}

func (t *Terminal) Read(ctx context.Context, dest []byte) (int, error) {
	if len(t.unread) == 0 {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case t.unread = <-t.input:
		}
	}
	n := copy(dest, t.unread)
	t.unread = t.unread[n:]
	return n, nil
}

func (t *Terminal) Write(ctx context.Context, chunk []byte) error {
	if len(chunk) > maxOutputChunk {
		return errors.New("VT output chunk exceeds limit")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	data := append(t.tail, chunk...)
	offset := 0
	for offset < len(data) {
		kind, n := ansi.Scan(data[offset:])
		if n == 0 {
			break
		}
		value := string(data[offset : offset+n])
		if err := t.token(ctx, kind, value); err != nil {
			return err
		}
		offset += n
	}
	t.tail = append(t.tail[:0], data[offset:]...)
	notify(t.updates)
	return nil
}

func (t *Terminal) token(ctx context.Context, kind ansi.Kind, value string) error {
	if response := queryReply(value); response != "" {
		return t.Send(ctx, []byte(response))
	}
	switch kind {
	case ansi.Text:
		t.screen().print(value, t.modes.Wrap)
	case ansi.Control:
		t.screen().control(value[0])
	case ansi.CSI:
		t.csi(value)
	case ansi.Escape:
		t.screen().escape(value)
	}
	return nil
}

func notify(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
