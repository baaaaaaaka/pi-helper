package attach

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/baaaaaaaka/pi-helper/internal/local/ansi"
)

const (
	inputChunk     = 32 * 1024
	maxPaste       = 2 * 1024 * 1024
	maxQueries     = 64
	escapeDelay    = 100 * time.Millisecond
	maxEscapeDelay = 10 * time.Second
	pasteStart     = "\x1b[200~"
	pasteEnd       = "\x1b[201~"
)

type queryQueue struct {
	mu      sync.Mutex
	pending []query
}

type query struct {
	family string
	id     int64
}

func (q *queryQueue) add(data string, id int64) error {
	family := queryFamily(data)
	if family == "" || id <= 0 {
		return errors.New("unsupported host terminal query")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == maxQueries {
		copy(q.pending, q.pending[1:])
		q.pending = q.pending[:maxQueries-1]
	}
	q.pending = append(q.pending, query{family: family, id: id})
	return nil
}

func (q *queryQueue) take(family string) int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, item := range q.pending {
		if item.family == family {
			copy(q.pending[i:], q.pending[i+1:])
			q.pending = q.pending[:len(q.pending)-1]
			return item.id
		}
	}
	return 0
}

func queryFamily(s string) string {
	switch {
	case s == "\x1b[c" || s == "\x1b[0c" || strings.HasPrefix(s, "\x1b[?") && strings.HasSuffix(s, "c"):
		return "DA1"
	case strings.HasPrefix(s, "\x1b[?") && strings.HasSuffix(s, "u"):
		return "kitty"
	case s == "\x1b[16t" || strings.HasPrefix(s, "\x1b[6;") && strings.HasSuffix(s, "t"):
		return "cell-size"
	case strings.HasPrefix(s, "\x1b]"):
		return oscFamily(s[2:])
	}
	return ""
}

func oscFamily(body string) string {
	key, tail, _ := strings.Cut(body, ";")
	switch key {
	case "10", "11", "7501":
		return key
	case "4":
		palette, _, _ := strings.Cut(tail, ";")
		switch palette {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13", "14", "15":
			return "4;" + palette
		}
	}
	return ""
}

func (s *Session) input(ctx context.Context, console Console, queries *queryQueue) error {
	parser := inputParser{escape: escapeTimeout(os.Getenv("PI_TUI_ESC_TIMEOUT"))}
	send := func(data string) error {
		req := request{Type: "terminal_input", Data: data}
		if family := queryFamily(data); family != "" {
			req.QueryID = queries.take(family)
			if req.QueryID == 0 {
				return nil
			}
			req.Type = "terminal_reply"
		}
		_, err := s.send(req)
		return err
	}
	var buf [inputChunk]byte
	for {
		n, err := parser.read(ctx, console, buf[:])
		if n > 0 {
			if parseErr := parser.feed(buf[:n], send); parseErr != nil {
				return parseErr
			}
		}
		switch {
		case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
			if err := parser.flush(send); err != nil {
				return err
			}
		case err != nil:
			return err
		case n == 0:
			return io.ErrNoProgress
		}
	}
}

func escapeTimeout(value string) time.Duration {
	ms, err := strconv.ParseFloat(value, 64)
	if err == nil && ms >= 0.001 && ms <= float64(maxEscapeDelay/time.Millisecond) {
		return time.Duration(ms * float64(time.Millisecond))
	}
	return escapeDelay
}

type inputParser struct {
	escape time.Duration
	tail   []byte
	paste  []byte
}

func (p *inputParser) read(ctx context.Context, console Console, buf []byte) (int, error) {
	if len(p.tail) == 0 || p.paste != nil || p.tail[0] != 0x1b || p.waitForReply() {
		return console.Read(ctx, buf)
	}
	ctx, cancel := context.WithTimeout(ctx, p.escape)
	defer cancel()
	return console.Read(ctx, buf)
}

func (p *inputParser) waitForReply() bool {
	const osc = "\x1b]"
	if len(p.tail) < len(osc) || string(p.tail[:len(osc)]) != osc {
		return false
	}
	return oscFamily(string(p.tail[len(osc):])) != "" && bytes.ContainsRune(p.tail, ';')
}

func (p *inputParser) flush(send func(string) error) error {
	tail := string(p.tail)
	p.tail = p.tail[:0]
	return send(tail)
}

func (p *inputParser) feed(chunk []byte, send func(string) error) error {
	data := append(p.tail, chunk...)
	consumed := 0
	for consumed < len(data) {
		left := data[consumed:]
		n, err := p.token(left, send)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
		consumed += n
	}
	p.tail = append(p.tail[:0], data[consumed:]...)
	return nil
}

func (p *inputParser) token(data []byte, send func(string) error) (int, error) {
	if p.paste != nil {
		return p.appendPaste(data, send)
	}
	kind, n := ansi.Scan(data)
	if n == 0 {
		return 0, nil
	}
	value := string(data[:n])
	if value == pasteStart {
		p.paste = append([]byte{}, pasteStart...)
		return n, nil
	}
	if kind == ansi.CSI && value == "\x1b[M" {
		if len(data) < n+3 {
			return 0, nil
		}
		n += 3
		value = string(data[:n])
	}
	if !utf8.ValidString(value) {
		return 0, errors.New("invalid UTF-8 in terminal input")
	}
	return n, send(value)
}

func (p *inputParser) appendPaste(data []byte, send func(string) error) (int, error) {
	n := len(data)
	i := bytes.Index(data, []byte(pasteEnd))
	if i >= 0 {
		n = i + len(pasteEnd)
	} else {
		for suffix := min(len(pasteEnd)-1, n); suffix > 0; suffix-- {
			if string(data[n-suffix:]) == pasteEnd[:suffix] {
				n -= suffix
				break
			}
		}
	}
	if len(p.paste)+n > maxPaste {
		return 0, errors.New("terminal paste exceeds size limit")
	}
	p.paste = append(p.paste, data[:n]...)
	if i < 0 {
		return n, nil
	}
	value := string(p.paste)
	p.paste = nil
	if !utf8.ValidString(value) {
		return 0, errors.New("invalid UTF-8 in terminal paste")
	}
	return n, send(value)
}
