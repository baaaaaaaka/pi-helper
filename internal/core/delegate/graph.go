package delegate

import (
	"context"
	"errors"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/machineregistry"
)

// MeetingChannel is the channel transport used by the registry adapter.
type MeetingChannel[M any] interface {
	Send(ctx context.Context, chat string, p channel.Part, token string) (channel.Sent, error)
	Edit(ctx context.Context, chat, id string, p channel.Part, token string) error
	CreateMeetingChat(ctx context.Context, title, key string, start, end time.Time) (channel.ChatInfo, M, error)
	GetMeeting(ctx context.Context, id string) (M, error)
	RenewMeeting(ctx context.Context, id string, start, end time.Time) (M, error)
	Owner(ctx context.Context) (id, name string, err error)
}

// TailReader reads a chat's most recently modified messages, newest first.
type TailReader interface {
	Recent(ctx context.Context, chat string, limit int) ([]channel.InboundMsg, error)
}

// NewGraph connects a meeting channel through its own meeting and HTML codecs.
func NewGraph[M any](ch MeetingChannel[M], htmlPart func(string) channel.Part, meeting func(M) machineregistry.OnlineMeeting) RegistryChannel {
	return graph[M]{MeetingChannel: ch, htmlPart: htmlPart, meeting: meeting}
}

type graph[M any] struct {
	MeetingChannel[M]
	htmlPart func(string) channel.Part
	meeting  func(M) machineregistry.OnlineMeeting
}

func (g graph[M]) SendHTML(ctx context.Context, chat, html string) (machineregistry.ChatMessage, error) {
	sent, err := g.MeetingChannel.Send(ctx, chat, g.htmlPart(html), "")
	if err != nil {
		return machineregistry.ChatMessage{}, statusError(err)
	}
	return machineregistry.ChatMessage{ID: sent.ID}, nil
}

func (g graph[M]) UpdateChatMessageHTML(ctx context.Context, chat, id, html string) error {
	return statusError(g.MeetingChannel.Edit(ctx, chat, id, g.htmlPart(html), ""))
}

func (g graph[M]) ListMessages(ctx context.Context, chat string, top int) ([]machineregistry.ChatMessage, error) {
	r, ok := g.MeetingChannel.(TailReader)
	if !ok {
		return nil, errors.New("registry: listing is not supported by this channel")
	}
	msgs, err := r.Recent(ctx, chat, top)
	if err != nil {
		return nil, statusError(err)
	}
	out := make([]machineregistry.ChatMessage, 0, len(msgs))
	for _, m := range msgs {
		// Code spans arrive as backticks around the token.
		text := strings.ReplaceAll(m.Text, "`", " ")
		out = append(out, machineregistry.ChatMessage{ID: m.ID,
			CreatedDateTime:      m.Created.UTC().Format(time.RFC3339Nano),
			LastModifiedDateTime: m.Modified.UTC().Format(time.RFC3339Nano),
			Body:                 machineregistry.ChatMessageBody{Content: html.EscapeString(text)}})
	}
	return out, nil
}

func (g graph[M]) CreateOrGetMeetingChatWindow(ctx context.Context, topic, key string, start, end time.Time) (machineregistry.Chat, machineregistry.OnlineMeeting, error) {
	info, mt, err := g.MeetingChannel.CreateMeetingChat(ctx, topic, key, start, end)
	if err != nil {
		return machineregistry.Chat{}, machineregistry.OnlineMeeting{}, statusError(err)
	}
	return machineregistry.Chat{ID: info.ID, Topic: info.Title, ChatType: "meeting", WebURL: info.URL}, g.meeting(mt), nil
}

func (g graph[M]) GetOnlineMeeting(ctx context.Context, id string) (machineregistry.OnlineMeeting, error) {
	mt, err := g.MeetingChannel.GetMeeting(ctx, id)
	if err != nil {
		return machineregistry.OnlineMeeting{}, statusError(err)
	}
	return g.meeting(mt), nil
}

func (g graph[M]) UpdateOnlineMeetingWindow(ctx context.Context, id string, start, end time.Time) (machineregistry.OnlineMeeting, error) {
	mt, err := g.MeetingChannel.RenewMeeting(ctx, id, start, end)
	if err != nil {
		return machineregistry.OnlineMeeting{}, statusError(err)
	}
	return g.meeting(mt), nil
}

// statusError gives machineregistry the HTTP class it repairs on (404: a
// lost card message or meeting) and keeps the channel error inside, so the
// engine still sees a Retry-After.
func statusError(err error) error {
	if err == nil {
		return nil
	}
	var th *channel.Throttled
	switch {
	case errors.Is(err, channel.ErrNotFound):
		return &machineregistry.StatusError{StatusCode: http.StatusNotFound, Err: err}
	case errors.As(err, &th):
		return &machineregistry.StatusError{StatusCode: http.StatusTooManyRequests, RetryAfter: th.RetryAfter, Err: err}
	}
	return err
}
