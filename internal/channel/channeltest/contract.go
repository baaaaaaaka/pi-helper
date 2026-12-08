package channeltest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
)

// SendFailure describes a single transport outcome to simulate on the next Send.
type SendFailure struct {
	Kind       SendFailureKind
	Scope      channel.ThrottleScope
	RetryAfter time.Duration
}

type SendFailureKind uint8

const (
	sendSucceeds SendFailureKind = iota
	SendThrottled
	SendAcceptedResponseLost
	SendDroppedResponseLost
)

// ContractFixture drives the service side of a fresh, isolated channel.
// FailNextSend injects one write attempt. Messages observes service state
// even for adapters without history. OverflowWindow makes two unread
// messages exceed one receive window. Use a marker-preserving service fixture
// when testing an adapter that advertises markers.
type ContractFixture struct {
	Channel        channel.Channel
	PostUser       func(chat, text string) (channel.InboundMsg, error)
	Messages       func(chat string) ([]channel.InboundMsg, error)
	FailNextSend   func(SendFailure)
	SendAttempts   func() int
	ThrottleCall   func(ctx context.Context, chat string, delay time.Duration) error
	OverflowWindow func() error
}

// RunContract tests the common channel behavior through an isolated fixture
// for each case. The factory must provide deterministic service-side controls.
func RunContract(t *testing.T, factory func(*testing.T) ContractFixture) {
	t.Helper()
	cases := []struct {
		name string
		test func(*testing.T, ContractFixture)
	}{
		{"order", checkOrder},
		{"open-thread", checkOpenThread},
		{"self-echo", checkSelfEcho},
		{"throttling", checkThrottling},
		{"ambiguous", checkAmbiguous},
		{"window-too-large", checkWindowLimit},
		{"edit", checkEdit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { tc.test(t, factory(t)) })
	}
}

func checkOrder(t *testing.T, f ContractFixture) {
	ctx := context.Background()
	ch := f.Channel
	id := openContractThread(t, ctx, ch, "order").ID
	other := openContractThread(t, ctx, ch, "other").ID
	first := postContract(t, f, id, "first")
	middle := postContract(t, f, other, "middle")
	last := postContract(t, f, id, "last")
	w := receiveContract(t, ctx, ch, id, "")
	want := []channel.InboundMsg{first, last}
	if ch.Caps().ReceiveModel != channel.ReceiveThreadPull {
		want = []channel.InboundMsg{first, middle, last}
	}
	if len(w.Msgs) != len(want) || w.Cursor == "" {
		t.Fatalf("ordered window = %+v", w)
	}
	for i, msg := range want {
		if got := w.Msgs[i]; got.ID != msg.ID || got.Chat != msg.Chat {
			t.Fatalf("message %d = %+v, want %s/%s", i, got, msg.Chat, msg.ID)
		}
	}
	ackContract(t, ctx, ch, w)

	next := postContract(t, f, id, "next")
	later := receiveContract(t, ctx, ch, id, w.Cursor)
	if _, ok := contractMessage(later.Msgs, id, next.ID); !ok || later.Cursor == "" {
		t.Fatalf("next window = %+v, want message %s", later, next.ID)
	}
	ackContract(t, ctx, ch, later)

	for i, text := range []string{"first send", "second send"} {
		_, err := ch.Send(ctx, id, renderContract(t, ctx, ch, text), fmt.Sprintf("order-%d", i+1))
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := f.SendAttempts(); n != 2 {
		t.Fatalf("send attempts = %d, want 2", n)
	}
}

func checkOpenThread(t *testing.T, f ContractFixture) {
	ctx := context.Background()
	ch := f.Channel
	first := openContractThread(t, ctx, ch, "same")
	again, err := ch.OpenThread(ctx, "contract-space", "same", "different title")
	other := openContractThread(t, ctx, ch, "different")
	if err != nil || first.ID == "" || first.ID != again.ID || first.ID == other.ID {
		t.Fatalf("same key = %+v / %+v, different key = %+v, err = %v", first, again, other, err)
	}
	separate, err := ch.OpenThread(ctx, "other-space", "same", "different space")
	distinct := ch.Caps().ThreadTopology == channel.ThreadInSpace
	if err != nil || separate.ID == "" || (separate.ID != first.ID) != distinct {
		t.Fatalf("cross-space thread = %+v, err = %v", separate, err)
	}
	var bad *channel.Rejected
	if _, err := ch.OpenThread(ctx, "contract-space", "", "empty key"); !errors.As(err, &bad) || !bad.Permanent {
		t.Fatalf("empty key = %v", err)
	}
}

func checkSelfEcho(t *testing.T, f ContractFixture) {
	ctx := context.Background()
	ch := f.Channel
	caps := ch.Caps()
	id := openContractThread(t, ctx, ch, "echo").ID
	p := renderContract(t, ctx, ch, "same answer")
	text := "same answer"
	texter, hasText := ch.(channel.PartTexter)
	if hasText {
		text = texter.PartText(p.Body)
	}
	user := postContract(t, f, id, text)
	const token = "contract-echo"
	sent, err := ch.Send(ctx, id, p, token)
	if err != nil || sent.ID == "" || sent.Time.IsZero() {
		t.Fatalf("send = %+v, %v", sent, err)
	}
	w := receiveContract(t, ctx, ch, id, "")
	ackContract(t, ctx, ch, w)
	prompt, userFound := contractMessage(w.Msgs, id, user.ID)
	if !userFound || !prompt.ByOwner || prompt.Marker != "" {
		t.Fatalf("owner message = %+v in %+v", prompt, w.Msgs)
	}
	if hasText && prompt.Hash != p.Hash {
		t.Fatalf("owner message hash = %q, want %q for identical text", prompt.Hash, p.Hash)
	}
	echo, echoed := contractMessage(w.Msgs, id, sent.ID)
	if echoed != caps.SelfEcho {
		t.Fatalf("self-echo = %v, want %v", echoed, caps.SelfEcho)
	}
	if echoed {
		assertEcho(t, caps, prompt, echo, p, token)
	}
}

func assertEcho(t *testing.T, caps channel.Caps, prompt, echo channel.InboundMsg, p channel.Part, token string) {
	t.Helper()
	if echo.Hash != p.Hash || echo.Chat != prompt.Chat {
		t.Fatalf("echo = %+v, want hash %s in %s", echo, p.Hash, prompt.Chat)
	}
	if caps.Identity == channel.IdentityBot {
		if caps.SenderID == "" || echo.From != caps.SenderID || prompt.From == echo.From || echo.ByOwner {
			t.Fatalf("bot echo = %+v, owner message = %+v", echo, prompt)
		}
	} else if !echo.ByOwner || prompt.From != echo.From {
		t.Fatalf("delegated echo = %+v, owner message = %+v", echo, prompt)
	}
	wantMarker := ""
	if caps.Markers {
		wantMarker = token
	}
	if echo.Marker != wantMarker {
		t.Fatalf("echo marker = %q, want %q", echo.Marker, wantMarker)
	}
}

func checkThrottling(t *testing.T, f ContractFixture) {
	ctx := context.Background()
	ch := f.Channel
	id := openContractThread(t, ctx, ch, "throttle").ID
	p := renderContract(t, ctx, ch, "answer")
	const delay = 7 * time.Second
	for _, scope := range []channel.ThrottleScope{channel.ScopeChat, channel.ScopeAccount} {
		f.FailNextSend(SendFailure{Kind: SendThrottled, Scope: scope, RetryAfter: delay})
		before := f.SendAttempts()
		_, err := ch.Send(ctx, id, p, "throttle-"+scope.String())
		assertThrottle(t, err, scope, delay)
		if n := f.SendAttempts() - before; n != 1 {
			t.Fatalf("%s throttle: %d attempts, want 1", scope, n)
		}
	}
	if n := len(contractMessages(t, f, id)); n != 0 {
		t.Fatalf("throttled sends stored %d messages", n)
	}
	assertThrottle(t, f.ThrottleCall(ctx, id, delay), channel.ScopeCall, delay)
	if _, err := ch.Send(ctx, id, p, "after-throttle"); err != nil {
		t.Fatalf("send after call-scoped throttle: %v", err)
	}
}

func checkAmbiguous(t *testing.T, f ContractFixture) {
	ctx := context.Background()
	ch := f.Channel
	p := renderContract(t, ctx, ch, "possibly sent")
	for _, tc := range []struct {
		kind SendFailureKind
		want int
	}{
		{SendAcceptedResponseLost, 1},
		{SendDroppedResponseLost, 0},
	} {
		id := openContractThread(t, ctx, ch, fmt.Sprint(tc.kind)).ID
		f.FailNextSend(SendFailure{Kind: tc.kind})
		before := f.SendAttempts()
		token := fmt.Sprintf("lost-attempt-%d", tc.kind)
		sent, err := ch.Send(ctx, id, p, token)
		if !channel.IsAmbiguous(err) || sent.ID != "" || f.SendAttempts()-before != 1 {
			t.Fatalf("unknown send = %+v, %v, attempts = %d", sent, err, f.SendAttempts()-before)
		}
		if got := len(contractMessages(t, f, id)); got != tc.want {
			t.Fatalf("stored messages = %d, want %d", got, tc.want)
		}
		if ch.Caps().ReadBack {
			assertReadBack(t, ctx, ch, id, token, p, tc.want)
		}
	}
}

func assertReadBack(t *testing.T, ctx context.Context, ch channel.Channel, id, token string, p channel.Part, want int) {
	t.Helper()
	msgs, err := ch.ReadBack(ctx, id, time.Time{})
	if err != nil || len(msgs) != want {
		t.Fatalf("read-back = %+v, %v, want %d messages", msgs, err, want)
	}
	if want != 0 && (msgs[0].Hash != p.Hash || (ch.Caps().Markers && msgs[0].Marker != token)) {
		t.Fatalf("read-back = %+v", msgs)
	}
}

func checkWindowLimit(t *testing.T, f ContractFixture) {
	ctx := context.Background()
	ch := f.Channel
	id := openContractThread(t, ctx, ch, "overflow").ID
	if err := f.OverflowWindow(); err != nil {
		t.Fatal(err)
	}
	postContract(t, f, id, "first")
	postContract(t, f, id, "second")
	w, err := ch.Receive(ctx, contractStream(ch, id), "")
	var tooLarge *channel.WindowTooLarge
	if !errors.As(err, &tooLarge) || len(w.Msgs) != 0 || w.Cursor != "" || w.Receipt != "" {
		t.Fatalf("overflow returned %+v, %v", w, err)
	}
	if tooLarge.SkipCursor == "" || tooLarge.Seen < 1 || tooLarge.Pages < 1 || tooLarge.OldestSeen.IsZero() || tooLarge.NewestSeen.Before(tooLarge.OldestSeen) {
		t.Fatalf("overflow metadata = %+v", tooLarge)
	}
	next := postContract(t, f, id, "after skip")
	w = receiveContract(t, ctx, ch, id, tooLarge.SkipCursor)
	if _, found := contractMessage(w.Msgs, id, next.ID); !found || w.Cursor == tooLarge.SkipCursor {
		t.Fatalf("window after skip = %+v", w)
	}
	ackContract(t, ctx, ch, w)
}

func checkEdit(t *testing.T, f ContractFixture) {
	ctx := context.Background()
	ch := f.Channel
	caps := ch.Caps()
	id := openContractThread(t, ctx, ch, "edit").ID
	user := postContract(t, f, id, "user draft")
	p := renderContract(t, ctx, ch, "bot draft")
	const token = "edit-token"
	sent, err := ch.Send(ctx, id, p, token)
	if err != nil {
		t.Fatal(err)
	}
	edited := renderContract(t, ctx, ch, "updated")
	assertEdit(t, ctx, f, id, user.ID, "", user.Hash, edited, caps.EditUserMessages)
	assertEdit(t, ctx, f, id, sent.ID, token, p.Hash, edited, caps.EditMessages)
}

func assertEdit(t *testing.T, ctx context.Context, f ContractFixture, chat, id, token, original string, edited channel.Part, allowed bool) {
	t.Helper()
	err := f.Channel.Edit(ctx, chat, id, edited, token)
	if allowed && err != nil {
		t.Fatalf("edit %s: %v", id, err)
	}
	if !allowed {
		var rejected *channel.Rejected
		if !errors.Is(err, channel.ErrNotEditable) && (!errors.As(err, &rejected) || !rejected.Permanent) {
			t.Fatalf("forbidden edit %s: %v", id, err)
		}
	}
	msg, found := contractMessage(contractMessages(t, f, chat), chat, id)
	want := original
	if allowed {
		want = edited.Hash
	}
	if !found || msg.Hash != want {
		t.Fatalf("stored edit = %+v, want %s with hash %s", msg, id, want)
	}
}

func assertThrottle(t *testing.T, err error, scope channel.ThrottleScope, delay time.Duration) {
	t.Helper()
	got, ok := channel.AsThrottled(err)
	if !ok || got.Scope != scope || got.RetryAfter != delay || channel.IsAmbiguous(err) {
		t.Fatalf("throttle = %v, want %s / %s", err, scope, delay)
	}
}

func contractStream(ch channel.Channel, id string) string {
	if ch.Caps().ReceiveModel == channel.ReceiveThreadPull {
		return id
	}
	return ""
}

func openContractThread(t *testing.T, ctx context.Context, ch channel.Channel, key string) channel.ChatInfo {
	t.Helper()
	info, err := ch.OpenThread(ctx, "contract-space", key, "contract thread")
	if err != nil || info.ID == "" {
		t.Fatalf("open thread %s = %+v, %v", key, info, err)
	}
	return info
}

func postContract(t *testing.T, f ContractFixture, id, text string) channel.InboundMsg {
	t.Helper()
	m, err := f.PostUser(id, text)
	if err != nil || m.ID == "" {
		t.Fatalf("post %q = %+v, %v", text, m, err)
	}
	return m
}

func renderContract(t *testing.T, ctx context.Context, ch channel.Channel, text string) channel.Part {
	t.Helper()
	parts, err := ch.Render(ctx, channel.RichDoc{Markdown: text})
	if err != nil || len(parts) != 1 {
		t.Fatalf("render %q = %+v, %v", text, parts, err)
	}
	p := parts[0]
	if p.Index != 1 || p.Count != 1 || p.Hash == "" || p.Size < 1 || p.Size > ch.Caps().PartLimit() {
		t.Fatalf("invalid rendered part = %+v", p)
	}
	return p
}

func receiveContract(t *testing.T, ctx context.Context, ch channel.Channel, id, cursor string) channel.Window {
	t.Helper()
	w, err := ch.Receive(ctx, contractStream(ch, id), cursor)
	if err != nil {
		t.Fatalf("receive from %q: %v", cursor, err)
	}
	return w
}

func ackContract(t *testing.T, ctx context.Context, ch channel.Channel, w channel.Window) {
	t.Helper()
	if ch.Caps().ReceiveModel != channel.ReceivePush {
		if w.Receipt != "" || !w.AckDeadline.IsZero() {
			t.Fatalf("non-push window carries an acknowledgement: %+v", w)
		}
		return
	}
	acker, ok := ch.(channel.PushAcker)
	if !ok || w.Receipt == "" || w.AckDeadline.IsZero() {
		t.Fatalf("invalid push window = %+v", w)
	}
	if err := acker.Ack(ctx, w.Receipt); err != nil {
		t.Fatal(err)
	}
}

func contractMessages(t *testing.T, f ContractFixture, id string) []channel.InboundMsg {
	t.Helper()
	msgs, err := f.Messages(id)
	if err != nil {
		t.Fatal(err)
	}
	return msgs
}

func contractMessage(msgs []channel.InboundMsg, chat, id string) (channel.InboundMsg, bool) {
	for _, msg := range msgs {
		if msg.Chat == chat && msg.ID == id {
			return msg, true
		}
	}
	return channel.InboundMsg{}, false
}
