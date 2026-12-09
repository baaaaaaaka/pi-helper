package piagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/hostframe"
)

const maxWireEvents = 1 << 20

type target struct {
	Path string `json:"path"`
	ID   string `json:"id"`
}

func (t target) session() session.SessionID {
	return session.SessionID{Path: t.Path, HeaderID: t.ID}
}

type request struct {
	Type        string  `json:"type"`
	ID          string  `json:"id"`
	Token       string  `json:"token,omitempty"`
	Target      *target `json:"target,omitempty"`
	InputID     string  `json:"inputId,omitempty"`
	Text        *string `json:"text,omitempty"`
	Images      []image `json:"images,omitempty"`
	Mode        string  `json:"mode,omitempty"`
	RunID       string  `json:"runId,omitempty"`
	ExpectedRun string  `json:"expectedRun,omitempty"`
	Selector    string  `json:"selector,omitempty"`
	Provider    string  `json:"provider,omitempty"`
	Model       string  `json:"model,omitempty"`
	Level       string  `json:"level,omitempty"`
}

type event struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Error   string          `json:"error"`
	Result  json.RawMessage `json:"result"`
	Target  target          `json:"target"`
	InputID string          `json:"inputId"`
	Source  string          `json:"source"`
	Status  string          `json:"status"`
	RunID   string          `json:"runId"`
	EntryID string          `json:"entryId"`
	Text    string          `json:"text"`
	Event   struct {
		Type        string `json:"type"`
		Error       string `json:"errorMessage"`
		FinalError  string `json:"finalError"`
		Attempt     int    `json:"attempt"`
		MaxAttempts int    `json:"maxAttempts"`
	} `json:"event"`
}

type wire struct {
	conn net.Conn
	stop func() bool
	next uint64
}

type replyError struct{ message string }

func (e *replyError) Error() string { return e.message }

func dial(ctx context.Context, ep Endpoint) (*wire, target, error) {
	conn, err := hostframe.Dial(ctx, ep.Socket, ep.Token)
	if err != nil {
		return nil, target{}, err
	}
	w := &wire{conn: conn, stop: context.AfterFunc(ctx, func() { _ = conn.Close() })}
	var result struct{ Target target }
	err = w.call(request{Type: "hello", Token: ep.Token}, &result, nil)
	if err != nil || result.Target.Path == "" || result.Target.ID == "" {
		w.close()
		return nil, target{}, errors.Join(err, errors.New("Pi host hello did not identify a session"))
	}
	return w, result.Target, nil
}

func (w *wire) rebind(ctx context.Context) error {
	if !w.stop() {
		return context.Canceled
	}
	w.stop = context.AfterFunc(ctx, func() { _ = w.conn.Close() })
	return nil
}

func (w *wire) close() {
	if w.stop() {
		_ = w.conn.Close()
	}
}

func (w *wire) call(q request, result any, observe func(event)) error {
	w.next++
	q.ID = strconv.FormatUint(w.next, 10)
	if err := hostframe.Write(w.conn, q); err != nil {
		return err
	}
	for i := 0; i < maxWireEvents; i++ {
		ev, err := hostframe.Read[event](w.conn)
		if err != nil {
			return err
		}
		if ev.Type != "response" {
			if observe != nil {
				observe(ev)
			}
			continue
		}
		if ev.ID != q.ID {
			return fmt.Errorf("unexpected Pi host response ID %s", ev.ID)
		}
		if ev.Error != "" {
			return &replyError{ev.Error}
		}
		return json.Unmarshal(ev.Result, result)
	}
	return errors.New("Pi host response exceeded event limit")
}
