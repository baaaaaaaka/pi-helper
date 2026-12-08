package teams

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/channel/channeltest"
	"github.com/baaaaaaaka/pi-helper/internal/channel/teams/testdata/fakegraph"
)

var _ channel.Channel = (*Adapter)(nil)

func TestTeamsChannelContract(t *testing.T) {
	channeltest.RunContract(t, func(t *testing.T) channeltest.ContractFixture {
		clock := func() time.Time { return time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC) }
		fg, a := newFake(t, fakegraph.Options{Now: clock}, func(c *Config) {
			c.Now, c.Overlap = clock, time.Millisecond
		})
		t.Cleanup(func() { noViolations(t, fg) })
		return channeltest.ContractFixture{
			Channel: a,
			PostUser: func(chat, text string) (channel.InboundMsg, error) {
				msg, err := fg.PostAsUser(chat, text)
				return contractStoredMessage(msg), err
			},
			Messages: func(chat string) ([]channel.InboundMsg, error) {
				stored := fg.Messages(chat)
				msgs := make([]channel.InboundMsg, 0, len(stored))
				for _, msg := range stored {
					msgs = append(msgs, contractStoredMessage(msg))
				}
				return msgs, nil
			},
			FailNextSend: func(f channeltest.SendFailure) { failContractSend(t, fg, f) },
			SendAttempts: func() int { return countRequests(fg, routePost) },
			ThrottleCall: func(ctx context.Context, chat string, delay time.Duration) error {
				fg.AddFault(fakegraph.Fault{Kind: fakegraph.FaultStatus, Route: routeMarkUnread, Status: 429, RetryAfter: delay, Times: 1})
				return a.MarkUnread(ctx, chat, time.Time{})
			},
			OverflowWindow: func() error { return overflowContractWindow(fg, a) },
		}
	})
}

func contractStoredMessage(m fakegraph.Message) channel.InboundMsg {
	text := m.PlainText()
	return channel.InboundMsg{Chat: m.ChatID, ID: m.ID, Text: text, Hash: channel.TextHash(text)}
}

func failContractSend(t *testing.T, fg *fakegraph.Server, f channeltest.SendFailure) {
	t.Helper()
	fault := fakegraph.Fault{Route: routePost, Times: 1}
	switch f.Kind {
	case channeltest.SendThrottled:
		fault.Kind, fault.Status = fakegraph.FaultStatus, 429
		fault.RetryAfter, fault.ThrottleScope = f.RetryAfter, f.Scope.String()
	case channeltest.SendAcceptedResponseLost:
		fault.Kind = fakegraph.FaultAcceptedLost
	case channeltest.SendDroppedResponseLost:
		fault.Kind = fakegraph.FaultDropBeforeAccept
	default:
		t.Fatalf("unhandled contract send failure %v", f.Kind)
	}
	fg.AddFault(fault)
}

func overflowContractWindow(fg *fakegraph.Server, a *Adapter) error {
	chats := fg.Chats()
	if len(chats) != 1 {
		return errors.New("expected one contract chat")
	}
	a.cfg.MaxPages = 1
	for range pageSize - 1 {
		if _, err := fg.PostAsUser(chats[0].ID, "page filler"); err != nil {
			return err
		}
	}
	return nil
}

func TestReceiveIgnoresCXPMarker(t *testing.T) {
	fg, a := newFake(t, fakegraph.Options{})
	chat := fg.CreateMeetingChatAsUser("other helper").ID
	post, err := fg.PostAsOtherHelper(chat, "<!-- codex-helper-outbox:peer-9 --><p>peer</p>")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := a.Get(context.Background(), chat, post.ID)
	if err != nil || msg.Marker != "" || msg.Text != "peer" {
		t.Fatalf("CXP message = %+v, %v", msg, err)
	}
}
