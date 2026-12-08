package hostctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/hostframe"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const (
	maxControlEvents = 1 << 20
	controlTimeout   = 5 * time.Second
)

type target struct {
	Path string `json:"path"`
	ID   string `json:"id"`
}

type controlImage struct {
	Type     string `json:"type"`
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

type controlRequest struct {
	ID      string         `json:"id"`
	Type    string         `json:"type"`
	Token   string         `json:"token,omitempty"`
	Target  *target        `json:"target,omitempty"`
	InputID string         `json:"inputId,omitempty"`
	Text    *string        `json:"text,omitempty"`
	Mode    DeliveryMode   `json:"mode,omitempty"`
	Images  []controlImage `json:"images,omitempty"`
}

type controlEvent struct {
	ID, Type, Error string
	Result          json.RawMessage
}

type idleStatus struct {
	Idle, Running, PendingInput, Question, Shell, Attached bool
	Token                                                  string
	LastUsed                                               int64
}

func (s idleStatus) activity() Activity {
	return Activity{
		LastUsed: time.UnixMilli(s.LastUsed), Running: s.Running || s.Attached,
		PendingInput: s.PendingInput, Question: s.Question, Shell: s.Shell,
	}
}

type controlClient struct {
	conn net.Conn
	next uint64
}

func withControl(ctx context.Context, endpoint attach.Endpoint, fn func(*controlClient, target) error) error {
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", endpoint.Path)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	client := &controlClient{conn: conn}
	var hello struct{ Target target }
	err = client.call(controlRequest{Type: "hello", Token: endpoint.Token}, &hello)
	if err != nil {
		return errors.Join(err, ctx.Err())
	}
	if hello.Target.Path == "" || hello.Target.ID == "" {
		return errors.New("host did not identify its session")
	}
	if err := fn(client, hello.Target); err != nil {
		return errors.Join(err, ctx.Err())
	}
	return nil
}

func (c *controlClient) call(q controlRequest, result any) error {
	c.next++
	q.ID = strconv.FormatUint(c.next, 10)
	if err := hostframe.Write(c.conn, q); err != nil {
		return err
	}
	for i := 0; i < maxControlEvents; i++ {
		ev, err := hostframe.Read[controlEvent](c.conn)
		if err != nil {
			return err
		}
		if ev.Type != "response" {
			continue
		}
		if ev.ID != q.ID {
			return fmt.Errorf("unexpected host response ID %s", ev.ID)
		}
		if ev.Error != "" {
			return fmt.Errorf("host %s: %s", q.Type, ev.Error)
		}
		return json.Unmarshal(ev.Result, result)
	}
	return errors.New("host response exceeded event limit")
}
