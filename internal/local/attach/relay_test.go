package attach

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
)

type consoleProbe struct {
	input   chan string
	output  chan string
	stalled chan struct{}
	size    Size
}

func (c *consoleProbe) Read(ctx context.Context, b []byte) (int, error) {
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case input := <-c.input:
		return copy(b, input), nil
	}
}

func (c *consoleProbe) Size() (Size, error) { return c.size, nil }

func (c *consoleProbe) Write(ctx context.Context, b []byte) error {
	if string(b) == "stall" && c.stalled != nil {
		close(c.stalled)
		<-ctx.Done()
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case c.output <- string(b):
		return nil
	}
}

func TestRelayFrameQueryResizeAndReplacement(t *testing.T) {
	ctx := t.Context()
	client, peer := net.Pipe()
	t.Cleanup(func() { peer.Close(); client.Close() })
	serverDone := make(chan error, 1)
	go func() { serverDone <- exercisePeer(peer) }()
	s, err := connect(ctx, client, "secret", Size{Columns: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	c := &consoleProbe{input: make(chan string, 2), output: make(chan string, 4), size: Size{Columns: 100, Rows: 40}}
	resizes := make(chan struct{}, 1)
	type result struct {
		reason Reason
		err    error
	}
	stopped := make(chan result, 1)
	go func() { r, err := s.Relay(ctx, c, resizes); stopped <- result{r, err} }()
	if output := <-c.output; output != "\x1b]11;?\x07" {
		t.Fatalf("output before frame_ready: %q", output)
	}
	c.input <- "\x1b]11;rgb:00/"
	c.input <- "00/00\x1b\\"
	if output := <-c.output; output != "\x1b[>1ufirst frame" {
		t.Fatalf("first frame: %q", output)
	}
	resizes <- struct{}{}
	if got := <-stopped; got.reason != Replaced || got.err != nil {
		t.Fatalf("replacement: %+v", got)
	}
	if output := <-c.output; output != "\x18\x1b[<u"+reset {
		t.Fatalf("local terminal reset: %q", output)
	}
	if err := <-serverDone; err != nil {
		t.Fatal(err)
	}
}

func exercisePeer(peer net.Conn) error {
	if err := handshake(peer, "\x1b[>1ufirst frame"); err != nil {
		return err
	}
	if err := writeFrame(peer, event{Type: "terminal_query", QueryID: 7, Data: "\x1b]11;?\x07"}); err != nil {
		return err
	}
	q, err := readRequest(peer)
	if err != nil {
		return err
	}
	if q.Type != "terminal_reply" || q.QueryID != 7 || q.Data != "\x1b]11;rgb:00/00/00\x1b\\" {
		return errors.New("unexpected terminal reply")
	}
	if err := writeFrame(peer, event{Type: "frame_ready"}); err != nil {
		return err
	}
	q, err = readRequest(peer)
	if err != nil {
		return err
	}
	if q.Type != "resize" || q.Columns != 100 || q.Rows != 40 {
		return errors.New("unexpected resize")
	}
	return writeFrame(peer, event{Type: "terminal_closed", Reason: Replaced})
}

func TestSlowRelayDisconnects(t *testing.T) {
	ctx := t.Context()
	client, peer := net.Pipe()
	t.Cleanup(func() { peer.Close(); client.Close() })
	c := &consoleProbe{output: make(chan string, 1), stalled: make(chan struct{})}
	sent := make(chan error, 1)
	go func() { sent <- saturatePeer(ctx, peer, c.stalled) }()
	s, err := connect(ctx, client, "secret", Size{Columns: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Relay(ctx, c, nil); !errors.Is(err, ErrSlow) {
		t.Fatalf("slow consumer: %v", err)
	}
	if output := <-c.output; output != "\x18"+reset {
		t.Fatalf("reset after slow consumer: %q", output)
	}
	if err := <-sent; !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("peer did not observe disconnect: %v", err)
	}
}

func saturatePeer(ctx context.Context, peer net.Conn, stalled <-chan struct{}) error {
	if err := handshake(peer, "stall"); err != nil {
		return err
	}
	if err := writeFrame(peer, event{Type: "frame_ready"}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-stalled:
	}
	for i := 0; i < maxEvents+2; i++ {
		if err := writeFrame(peer, event{Type: "terminal_output", Data: "more"}); err != nil {
			return err
		}
	}
	return errors.New("buffer accepted too many events")
}

func handshake(peer net.Conn, prelude string) error {
	q, err := readRequest(peer)
	if err != nil {
		return err
	}
	if q.Type != "hello" || q.Token != "secret" {
		return errors.New("missing host token")
	}
	if err := writeFrame(peer, event{Type: "response", ID: q.ID}); err != nil {
		return err
	}
	q, err = readRequest(peer)
	if err != nil {
		return err
	}
	if q.Type != "attach" || q.Columns != 80 || q.Rows != 24 {
		return errors.New("invalid attach")
	}
	if err := writeFrame(peer, event{Type: "terminal_output", Data: prelude}); err != nil {
		return err
	}
	return writeFrame(peer, event{Type: "response", ID: q.ID})
}

func readRequest(r io.Reader) (request, error) {
	var q request
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return q, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n > maxFrame {
		return q, errors.New("test request exceeds frame limit")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return q, err
	}
	return q, json.Unmarshal(data, &q)
}

func TestInputLargePasteAndSuspend(t *testing.T) {
	payload := pasteStart + strings.Repeat("中", (1<<20)/3) + "\x1a" + pasteEnd
	for size := 1; size <= 17; size += 8 {
		mixed := []byte(payload + "\x1a\x1b[122;5u")
		var got []string
		var p inputParser
		for start := 0; start < len(mixed); start += size {
			if err := p.feed(mixed[start:min(start+size, len(mixed))], func(s string) error { got = append(got, s); return nil }); err != nil {
				t.Fatal(err)
			}
		}
		if len(got) != 3 || got[0] != payload || got[1] != "\x1a" || got[2] != "\x1b[122;5u" {
			t.Fatalf("chunk size %d produced %d input events", size, len(got))
		}
	}
}
