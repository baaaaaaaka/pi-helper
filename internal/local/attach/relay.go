package attach

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type Reason string

const (
	Detached  Reason = "detach"
	Replaced  Reason = "replaced"
	Suspended Reason = "suspend"
	Slow      Reason = "slow"
)

const (
	reset = "\x1b[?2026l\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l" +
		"\x1b[?2031l\x1b[?1004l\x1b[?2004l\x1b[?7h\x1b[?25h\x1b[?1049l\x1b[0m\x1b]9;4;0\x07"
	consoleTimeout = 2 * time.Second
)

// Console I/O must return when its context is canceled.
type Console interface {
	Read(context.Context, []byte) (int, error)
	Write(context.Context, []byte) error
	Size() (Size, error)
}

type receiver struct {
	events chan event
	queued atomic.Int64
}

func (r *receiver) offer(ev event) error {
	if r.queued.Add(int64(len(ev.Data))) <= maxBuffered {
		select {
		case r.events <- ev:
			return nil
		default:
		}
	}
	return ErrSlow
}

func (s *Session) receive(r *receiver) error {
	for _, ev := range s.prelude {
		if err := r.offer(ev); err != nil || ev.Type == "terminal_closed" {
			return err
		}
	}
	s.prelude = nil
	for {
		ev, err := s.read()
		if err != nil {
			return err
		}
		if !ev.terminal() {
			if err := ev.responseError(); err != nil {
				return err
			}
			continue
		}
		if err := r.offer(ev); err != nil || ev.Type == "terminal_closed" {
			return err
		}
	}
}

func (s *Session) Relay(parent context.Context, console Console, resized <-chan struct{}) (why Reason, err error) {
	if !s.relayed.CompareAndSwap(false, true) {
		return "", errors.New("host connection already relayed")
	}
	ctx, cancel := context.WithCancelCause(parent)
	var queries queryQueue
	r := &receiver{events: make(chan event, maxEvents)}
	var workers sync.WaitGroup
	stop := context.AfterFunc(ctx, func() { s.Close() })
	display := renderer{}
	if os.Getenv("NO_COLOR") != "" {
		display.plain = &sgrFilter{}
	}
	defer func() {
		cancel(nil)
		stop()
		closeErr := s.Close()
		workers.Wait()
		resetCtx, stopReset := context.WithTimeout(context.WithoutCancel(parent), consoleTimeout)
		defer stopReset()
		err = errors.Join(err, closeErr, console.Write(resetCtx, display.reset()))
		if why == "" && errors.Is(err, ErrSlow) {
			why = Slow
		}
	}()
	workers.Go(func() { runPump(cancel, func() error { return s.receive(r) }) })
	workers.Go(func() { runPump(cancel, func() error { return s.input(ctx, console, &queries) }) })
	return s.display(ctx, console, resized, r, &queries, &display)
}

func runPump(cancel context.CancelCauseFunc, pump func() error) {
	if err := pump(); err != nil {
		cancel(err)
	}
}

func (s *Session) display(ctx context.Context, console Console, resized <-chan struct{}, r *receiver, queries *queryQueue, out *renderer) (Reason, error) {
	for {
		select {
		case <-ctx.Done():
			return "", context.Cause(ctx)
		case _, ok := <-resized:
			if !ok {
				resized = nil
				continue
			}
			if err := s.resize(console); err != nil {
				return "", err
			}
		case ev := <-r.events:
			r.queued.Add(-int64(len(ev.Data)))
			if ev.Type == "terminal_closed" {
				return reason(ev.Reason)
			}
			if err := out.event(ctx, console, queries, ev); err != nil {
				return "", errors.Join(err, context.Cause(ctx))
			}
		}
	}
}

func reason(value Reason) (Reason, error) {
	switch value {
	case Detached, Replaced, Suspended:
		return value, nil
	case Slow:
		return value, ErrSlow
	default:
		return "", fmt.Errorf("invalid terminal close reason %q", value)
	}
}

func (s *Session) resize(console Console) error {
	size, err := console.Size()
	if err != nil {
		return err
	}
	if !size.Valid() {
		return errors.New("invalid resized terminal dimensions")
	}
	_, err = s.send(request{Type: "resize", Columns: size.Columns, Rows: size.Rows})
	return err
}

type renderer struct {
	ready bool
	first bytes.Buffer
	modes keyboardModes
	plain *sgrFilter
}

func (r *renderer) event(ctx context.Context, console Console, queries *queryQueue, ev event) error {
	switch ev.Type {
	case "terminal_query":
		if err := queries.add(ev.Data, ev.QueryID); err != nil {
			return err
		}
		return writeConsole(ctx, console, []byte(ev.Data))
	case "frame_ready":
		if !r.ready {
			r.ready = true
			err := r.write(ctx, console, r.first.Bytes())
			r.first = bytes.Buffer{}
			return err
		}
	case "terminal_output":
		if r.ready {
			return r.write(ctx, console, []byte(ev.Data))
		}
		if r.first.Len()+len(ev.Data) > maxBuffered {
			return ErrSlow
		}
		_, err := r.first.WriteString(ev.Data)
		return err
	}
	return nil
}

func (r *renderer) write(ctx context.Context, console Console, data []byte) error {
	r.modes.observe(data)
	if r.plain != nil {
		data = r.plain.write(data)
	}
	return writeConsole(ctx, console, data)
}

func writeConsole(ctx context.Context, console Console, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, consoleTimeout)
	defer cancel()
	err := console.Write(ctx, data)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.Join(ErrSlow, err)
	}
	return err
}

type Link interface {
	io.Closer
	Done() <-chan struct{}
	Relay(context.Context, Console, <-chan struct{}) (Reason, error)
}
