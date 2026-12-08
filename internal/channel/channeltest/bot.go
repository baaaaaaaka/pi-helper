package channeltest

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
)

const (
	botSenderID     = "bot"
	botMaxPartChars = 64
	botAckTimeout   = 3 * time.Second
)

// Bot is an in-memory channel with a push subscription and a separate sender.
type Bot struct {
	*Fake

	acked       int64
	skipCursor  string
	pending     channel.Window
	receiptSeq  uint64
	lastReceipt string
	ackFault    func() error
}

func NewBot() *Bot {
	f := New()
	f.SetCaps(channel.Caps{
		Identity:       channel.IdentityBot,
		SenderID:       botSenderID,
		OwnerBinding:   channel.OwnerPaired,
		SelfEcho:       true,
		EditMessages:   true,
		ReceiveModel:   channel.ReceivePush,
		AckTimeout:     botAckTimeout,
		ThreadTopology: channel.ThreadInSpace,
		SizeUnit:       channel.SizeCharacters,
		MaxPartChars:   botMaxPartChars,
	})
	return &Bot{Fake: f}
}

// Receive drains the buffered account stream. At most one window is in
// flight so expiry cannot admit later messages ahead of a redelivery.
func (b *Bot) Receive(_ context.Context, stream, cursor string) (channel.Window, error) {
	if stream != "" {
		return channel.Window{}, &channel.Rejected{Permanent: true, Err: fmt.Errorf("push deliveries need an empty stream")}
	}
	after, err := parseCursor(cursor)
	if err != nil {
		return channel.Window{}, err
	}
	if err := b.receiveFault(stream); err != nil {
		return channel.Window{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if after > b.acked && cursor != b.pending.Cursor && cursor != b.skipCursor {
		return channel.Window{}, &channel.Rejected{Permanent: true, Err: fmt.Errorf("unacknowledged cursor %q", cursor)}
	}
	now := b.now()
	if b.pending.Receipt != "" {
		if !now.Before(b.pending.AckDeadline) {
			b.issueReceipt(now)
		}
		return b.copyDelivery(), nil
	}
	if after > b.acked {
		b.advance(after)
	}
	w, err := b.window(b.acked, b.updates)
	if err != nil {
		var tooLarge *channel.WindowTooLarge
		if errors.As(err, &tooLarge) {
			b.skipCursor = tooLarge.SkipCursor
		}
		return channel.Window{}, err
	}
	w.Requests = 0
	if len(w.Msgs) == 0 {
		return w, nil
	}
	b.skipCursor = ""
	b.pending = w
	b.issueReceipt(now)
	return b.copyDelivery(), nil
}

func (b *Bot) issueReceipt(now time.Time) {
	b.receiptSeq++
	b.pending.Receipt = "receipt-" + strconv.FormatUint(b.receiptSeq, 10)
	b.pending.AckDeadline = now.Add(b.caps.AckTimeout)
}

func (b *Bot) copyDelivery() channel.Window {
	w := b.pending
	w.Msgs = append([]channel.InboundMsg(nil), w.Msgs...)
	return w
}

func (b *Bot) Ack(_ context.Context, receipt string) error {
	b.mu.Lock()
	hook := b.ackFault
	b.mu.Unlock()
	if hook != nil {
		if err := hook(); err != nil {
			return err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if receipt != "" && receipt == b.lastReceipt {
		return nil
	}
	if receipt == "" || receipt != b.pending.Receipt || !b.now().Before(b.pending.AckDeadline) {
		return &channel.Rejected{Permanent: true, Err: channel.ErrAckExpired}
	}
	after, err := parseCursor(b.pending.Cursor)
	if err != nil {
		return err
	}
	b.advance(after)
	b.lastReceipt = receipt
	b.pending = channel.Window{}
	return nil
}

func (b *Bot) advance(after int64) {
	end := sort.Search(len(b.updates), func(i int) bool { return b.updates[i].seq > after })
	clear(b.updates[:end])
	b.updates = b.updates[end:]
	b.acked, b.skipCursor = after, ""
}

func (b *Bot) ReadBack(context.Context, string, time.Time) ([]channel.InboundMsg, error) {
	return nil, botUnsupported()
}

func (b *Bot) Get(context.Context, string, string) (channel.InboundMsg, error) {
	return channel.InboundMsg{}, botUnsupported()
}

func (b *Bot) HistoryPage(context.Context, string, time.Time, string) ([]channel.InboundMsg, string, error) {
	return nil, "", botUnsupported()
}

func (b *Bot) MarkUnread(context.Context, string, time.Time) error {
	return botUnsupported()
}

func botUnsupported() error {
	return &channel.Rejected{Permanent: true, Err: channel.ErrUnsupported}
}

var (
	_ channel.Channel   = (*Bot)(nil)
	_ channel.PushAcker = (*Bot)(nil)
)
