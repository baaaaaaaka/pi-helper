package channeltest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
)

func TestContract(t *testing.T) {
	t.Run("delegated", func(t *testing.T) {
		RunContract(t, func(*testing.T) ContractFixture { return fakeFixture(New(), nil) })
	})
	t.Run("account-updates", func(t *testing.T) {
		RunContract(t, func(*testing.T) ContractFixture {
			f := New()
			caps := f.Caps()
			caps.ReceiveModel = channel.ReceiveAccountUpdates
			caps.SelfEcho = false
			f.SetCaps(caps)
			return fakeFixture(f, nil)
		})
	})
	t.Run("bot", func(t *testing.T) {
		RunContract(t, func(*testing.T) ContractFixture {
			bot := NewBot()
			return fakeFixture(bot.Fake, bot)
		})
	})
}

func fakeFixture(f *Fake, bot *Bot) ContractFixture {
	var ch channel.Channel = f
	if bot != nil {
		ch = bot
	}
	attempts := 0
	var next SendFailure
	f.SendFault = func(_ string, _ channel.Part) (bool, error) {
		attempts++
		failure := next
		next = SendFailure{}
		cause := errors.New("simulated transport failure")
		switch failure.Kind {
		case SendThrottled:
			return false, &channel.Throttled{Scope: failure.Scope, RetryAfter: failure.RetryAfter, Err: cause}
		case SendAcceptedResponseLost:
			return true, &channel.Ambiguous{Err: cause}
		case SendDroppedResponseLost:
			return false, &channel.Ambiguous{Err: cause}
		default:
			return false, nil
		}
	}
	return ContractFixture{
		Channel:      ch,
		PostUser:     func(chat, text string) (channel.InboundMsg, error) { return f.PostUser(chat, text), nil },
		Messages:     func(chat string) ([]channel.InboundMsg, error) { return f.Messages(chat), nil },
		FailNextSend: func(failure SendFailure) { next = failure },
		SendAttempts: func() int { return attempts },
		ThrottleCall: func(ctx context.Context, chat string, delay time.Duration) error {
			return throttleFakeCall(ctx, f, bot, chat, delay)
		},
		OverflowWindow: func() error { f.MaxWindow = 1; return nil },
	}
}

func throttleFakeCall(ctx context.Context, f *Fake, bot *Bot, chat string, delay time.Duration) error {
	fault := fmt.Errorf("simulated transport: %w", &channel.Throttled{Scope: channel.ScopeCall, RetryAfter: delay})
	if bot == nil {
		f.MarkUnreadFault = func(string) error { return fault }
		defer func() { f.MarkUnreadFault = nil }()
		return f.MarkUnread(ctx, chat, time.Time{})
	}
	f.PostUser(chat, "pending ack")
	w, err := bot.Receive(ctx, "", "")
	if err != nil {
		return err
	}
	bot.ackFault = func() error { return fault }
	defer func() { bot.ackFault = nil }()
	return bot.Ack(ctx, w.Receipt)
}

func TestBotPushRedelivery(t *testing.T) {
	bot := NewBot()
	ctx := context.Background()
	id := openContractThread(t, ctx, bot, "push").ID
	first := bot.PostUser(id, "one")
	w := receiveContract(t, ctx, bot, id, "")
	if len(w.Msgs) != 1 || w.Msgs[0].ID != first.ID || w.AckDeadline != first.Created.Add(bot.Caps().AckTimeout) {
		t.Fatalf("initial delivery = %+v", w)
	}
	second := bot.PostUser(id, "two")
	if _, err := bot.Receive(ctx, "", "999"); err == nil {
		t.Fatal("accepted a cursor beyond the pending delivery")
	}
	if again := receiveContract(t, ctx, bot, id, w.Cursor); again.Receipt != w.Receipt || len(again.Msgs) != 1 {
		t.Fatalf("delivery before ack = %+v", again)
	}
	bot.SetClock(w.AckDeadline)
	if err := bot.Ack(ctx, w.Receipt); !errors.Is(err, channel.ErrAckExpired) {
		t.Fatalf("expired ack = %v", err)
	}
	redelivery := receiveContract(t, ctx, bot, id, "")
	if redelivery.Receipt == w.Receipt || len(redelivery.Msgs) != 1 || redelivery.Msgs[0].ID != first.ID {
		t.Fatalf("redelivery = %+v", redelivery)
	}
	if err := bot.Ack(ctx, w.Receipt); !errors.Is(err, channel.ErrAckExpired) {
		t.Fatalf("stale ack after redelivery = %v", err)
	}
	ackContract(t, ctx, bot, redelivery)
	ackContract(t, ctx, bot, redelivery)
	if next := receiveContract(t, ctx, bot, id, ""); len(next.Msgs) != 1 || next.Msgs[0].ID != second.ID {
		t.Fatalf("delivery after ack = %+v", next)
	}
}

func TestBotPartSizeCountsCharacters(t *testing.T) {
	bot := NewBot()
	ctx := context.Background()
	id := openContractThread(t, ctx, bot, "sizes").ID
	doc := channel.RichDoc{Markdown: strings.Repeat("甲🙂", 50)}
	parts, err := bot.Render(ctx, doc)
	if err != nil || len(parts) < 2 {
		t.Fatalf("parts = %d, err = %v", len(parts), err)
	}
	var rendered strings.Builder
	for i, p := range parts {
		if p.Index != i+1 || p.Count != len(parts) || p.Size > bot.Caps().MaxPartChars || p.Size != len([]rune(p.Body)) {
			t.Fatalf("part = %+v", p)
		}
		_, body, _ := strings.Cut(p.Body, "\n")
		rendered.WriteString(body)
		if _, err := bot.Send(ctx, id, p, ""); err != nil {
			t.Fatal(err)
		}
	}
	if rendered.String() != doc.Markdown {
		t.Fatalf("rendered %q, want %q", rendered.String(), doc.Markdown)
	}
	oversized := channel.Part{Body: strings.Repeat("甲", bot.Caps().MaxPartChars+1)}
	var rejected *channel.Rejected
	if _, err := bot.Send(ctx, id, oversized, ""); !errors.As(err, &rejected) || !rejected.Permanent {
		t.Fatalf("oversized send = %v", err)
	}
}

func TestBotHasNoReadBack(t *testing.T) {
	bot := NewBot()
	ctx := context.Background()
	id := openContractThread(t, ctx, bot, "readback").ID
	user := bot.PostUser(id, "prompt")
	if _, err := bot.ReadBack(ctx, id, time.Time{}); !errors.Is(err, channel.ErrUnsupported) {
		t.Fatalf("ReadBack = %v", err)
	}
	if _, err := bot.Get(ctx, id, user.ID); !errors.Is(err, channel.ErrUnsupported) {
		t.Fatalf("Get = %v", err)
	}
}
