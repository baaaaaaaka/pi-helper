// Package channeltest provides an in-memory channel.Channel for core unit
// tests. It models what the core relies on: ordered streams with opaque
// cursors, self-echo of own posts, hidden markers (optionally stripped),
// injectable send/receive faults and simple files. It does not model any
// real service's formatting.
package channeltest

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
)

// Owner is the id of the signed-in account in the fake.
const Owner = "owner"

const (
	maxFakeChats        = 1 << 14
	maxFakeChatMessages = 1 << 16
	maxFakeUpdates      = 1 << 16
	maxFakeFiles        = 1 << 10
	maxFakeFileBytes    = 64 << 20
	fakeHistoryPageSize = 50
)

type threadKey struct {
	space, key string
}

// Fake is an in-memory channel. The zero value is not usable; call New.
type Fake struct {
	mu      sync.Mutex
	caps    channel.Caps
	seq     int64
	now     func() time.Time
	chats   map[string]*chat
	keys    map[threadKey]string
	updates []stored
	files   map[string][]byte // Ref -> content

	// Set the following fixture controls before running concurrent calls.

	// StripMarkers makes the fake drop hidden markers like a service that
	// sanitises HTML comments.
	StripMarkers bool
	// SendFault, when set, runs before every Send. Returning a non-nil error
	// fails the send; deliver=true still stores the message first (the
	// "accepted but response lost" case, usually with a *channel.Ambiguous).
	SendFault func(chat string, p channel.Part) (deliver bool, err error)
	// ReceiveFault, when set, can fail Receive/ReadBack/Get (e.g. *channel.Throttled).
	ReceiveFault func(stream string) error
	// MarkUnreadFault, when set, can fail MarkUnread.
	MarkUnreadFault func(chat string) error
	// MaxWindow, when > 0, makes Receive fail with *channel.WindowTooLarge
	// when more than MaxWindow messages are pending.
	MaxWindow int
	// HistoryPageSize is the page size of HistoryPage (default 50).
	HistoryPageSize int

	historyPages int
}

type chat struct {
	info    channel.ChatInfo
	msgs    []stored
	readAt  time.Time
	unreads int
}

type stored struct {
	seq int64
	msg channel.InboundMsg
	own bool
}

// New returns a fake with Teams-like capabilities and a deterministic clock
// that advances one millisecond per message.
func New() *Fake {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := &Fake{
		caps: channel.Caps{
			ReadBack: true, SelfEcho: true, Mentions: true, Quotes: true,
			Markers: true, HostedFiles: true, EditMessages: true, MarkUnread: true,
			MaxPartBytes: 4096, EditUserMessages: true,
		},
		chats: map[string]*chat{},
		keys:  map[threadKey]string{},
		files: map[string][]byte{},
	}
	f.now = func() time.Time { return base.Add(time.Duration(f.seq) * time.Millisecond) }
	return f
}

// SetCaps sets the fixture capabilities. Set the receive model before posting.
func (f *Fake) SetCaps(c channel.Caps) { f.mu.Lock(); f.caps = c; f.mu.Unlock() }

func (f *Fake) Caps() channel.Caps { f.mu.Lock(); defer f.mu.Unlock(); return f.caps }

func (f *Fake) Owner(context.Context) (string, string, error) { return Owner, "Owner", nil }

func parseCursor(cursor string) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	after, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil || after < 0 {
		return 0, &channel.Rejected{Permanent: true, Err: fmt.Errorf("bad cursor %q", cursor)}
	}
	return after, nil
}

func (f *Fake) Receive(_ context.Context, stream, cursor string) (channel.Window, error) {
	after, err := parseCursor(cursor)
	if err != nil {
		return channel.Window{}, err
	}
	if err := f.receiveFault(stream); err != nil {
		return channel.Window{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.caps.ReceiveModel == channel.ReceiveAccountUpdates {
		if stream != "" {
			return channel.Window{}, &channel.Rejected{Permanent: true, Err: fmt.Errorf("account updates need an empty stream")}
		}
		return f.window(after, f.updates)
	}
	c := f.chats[stream]
	if c == nil {
		return f.window(after, nil)
	}
	return f.window(after, c.msgs)
}

func (f *Fake) window(after int64, entries []stored) (channel.Window, error) {
	w := channel.Window{Cursor: strconv.FormatInt(after, 10), Requests: 1}
	for _, s := range entries {
		if s.seq <= after || f.hiddenEcho(s) {
			continue
		}
		w.Msgs = append(w.Msgs, s.msg)
		w.Cursor = strconv.FormatInt(s.seq, 10)
	}
	if f.MaxWindow > 0 && len(w.Msgs) > f.MaxWindow {
		return channel.Window{}, &channel.WindowTooLarge{Pages: f.MaxWindow, Seen: len(w.Msgs), OldestSeen: w.Msgs[0].Modified, NewestSeen: w.Msgs[len(w.Msgs)-1].Modified, SkipCursor: w.Cursor}
	}
	return w, nil
}

func (f *Fake) hiddenEcho(s stored) bool {
	return !f.caps.SelfEcho && s.own
}

func (f *Fake) Send(_ context.Context, chatID string, p channel.Part, token string) (channel.Sent, error) {
	if err := f.validatePart(p); err != nil {
		return channel.Sent{}, err
	}
	if hook := f.sendFault(); hook != nil {
		deliver, err := hook(chatID, p)
		if err != nil {
			if deliver {
				if _, storeErr := f.store(chatID, p, token); storeErr != nil {
					return channel.Sent{}, storeErr
				}
			}
			return channel.Sent{}, err
		}
	}
	if _, ok := f.Chat(chatID); !ok {
		return channel.Sent{}, &channel.Rejected{Permanent: true, Err: fmt.Errorf("chat %s: %w", chatID, channel.ErrNotFound)}
	}
	m, err := f.store(chatID, p, token)
	if err != nil {
		return channel.Sent{}, err
	}
	return channel.Sent{ID: m.ID, Time: m.Created}, nil
}

func (f *Fake) validatePart(p channel.Part) error {
	c := f.Caps()
	if c.SizeUnit == channel.SizeCharacters && c.SizeUnit.Count(p.Body) > c.PartLimit() {
		return &channel.Rejected{Permanent: true, Err: fmt.Errorf("part exceeds %d characters", c.PartLimit())}
	}
	return nil
}

// Edit moves the revised message to the end of the stream.
func (f *Fake) Edit(_ context.Context, chatID, id string, p channel.Part, token string) error {
	if err := f.validatePart(p); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.chats[chatID]
	if c == nil {
		return &channel.Rejected{Permanent: true, Err: fmt.Errorf("chat %s: %w", chatID, channel.ErrNotFound)}
	}
	for i, s := range c.msgs {
		if s.msg.ID != id {
			continue
		}
		if !f.canEdit(s) {
			return &channel.Rejected{Permanent: true, Err: fmt.Errorf("message %s: %w", id, channel.ErrNotEditable)}
		}
		m := s.msg
		m.Text, m.Hash, m.Edited, m.Marker = p.Body, channel.TextHash(p.Body), true, ""
		if token != "" && !f.StripMarkers && f.caps.Markers {
			m.Marker = token
		}
		s.msg = m
		return f.revise(c, i, s)
	}
	return &channel.Rejected{Permanent: true, Err: fmt.Errorf("message %s/%s: %w", chatID, id, channel.ErrNotFound)}
}

func (f *Fake) canEdit(s stored) bool {
	if s.own {
		return f.caps.EditMessages
	}
	return s.msg.ByOwner && f.caps.EditUserMessages
}

func (f *Fake) revise(c *chat, i int, s stored) error {
	if err := f.checkUpdates(); err != nil {
		return err
	}
	f.seq++
	s.seq, s.msg.Modified = f.seq, f.now()
	copy(c.msgs[i:], c.msgs[i+1:])
	c.msgs[len(c.msgs)-1] = s
	f.recordUpdate(s)
	return nil
}

// SetMessagePrefix updates the first line of one of this account's messages.
func (f *Fake) SetMessagePrefix(_ context.Context, chatID, id, prefix string, present bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.chats[chatID]
	if c == nil {
		return &channel.Rejected{Permanent: true, Err: fmt.Errorf("chat %s: %w", chatID, channel.ErrNotFound)}
	}
	for i, s := range c.msgs {
		if s.msg.ID != id {
			continue
		}
		if !f.canEdit(s) {
			return &channel.Rejected{Permanent: true, Err: fmt.Errorf("message %s: %w", id, channel.ErrNotEditable)}
		}
		lines := strings.SplitN(s.msg.Text, "\n", 2)
		marked := strings.TrimSpace(lines[0]) == prefix
		if marked == present {
			return nil
		}
		if present {
			s.msg.Text = prefix + "\n" + s.msg.Text
		} else if len(lines) == 2 {
			s.msg.Text = lines[1]
		} else {
			s.msg.Text = ""
		}
		s.msg.Hash, s.msg.Edited = channel.TextHash(s.msg.Text), true
		return f.revise(c, i, s)
	}
	return &channel.Rejected{Permanent: true, Err: fmt.Errorf("message %s/%s: %w", chatID, id, channel.ErrNotFound)}
}

// SetPendingQuestions models one atomic decoration edit.
func (f *Fake) SetPendingQuestions(ctx context.Context, chatID, id string, pending channel.PendingQuestions) error {
	questions := pending.Items
	if len(questions) > maxFakeDocEntries {
		return fixtureFull("pending questions")
	}
	const prefix = "❓Pending agent question"
	if err := f.SetMessagePrefix(ctx, chatID, id, prefix, len(questions) > 0); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.chats[chatID]
	for i := range c.msgs {
		s := &c.msgs[i]
		if s.msg.ID != id {
			continue
		}
		body, _, _ := strings.Cut(s.msg.Text, "\n\n❓ Pending questions")
		if len(questions) > 0 {
			body += "\n\n❓ Pending questions"
			for _, q := range questions {
				body += "\n" + q.ID + " · " + q.Title + " -> " + q.MessageID
			}
		}
		s.msg.Text = body
		s.msg.Hash = channel.TextHash(body)
		break
	}
	return nil
}

// MarkUnread records readAt for the chat; see Unread.
func (f *Fake) MarkUnread(_ context.Context, chatID string, readAt time.Time) error {
	f.mu.Lock()
	hook := f.MarkUnreadFault
	f.mu.Unlock()
	if hook != nil {
		if err := hook(chatID); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.chats[chatID]
	if c == nil {
		return &channel.Rejected{Permanent: true, Err: fmt.Errorf("chat %s: %w", chatID, channel.ErrNotFound)}
	}
	c.readAt = readAt
	c.unreads++
	return nil
}

// Unread returns the last MarkUnread readAt of chat and how often it was called.
func (f *Fake) Unread(chatID string) (time.Time, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.chats[chatID]; c != nil {
		return c.readAt, c.unreads
	}
	return time.Time{}, 0
}

func (f *Fake) ReadBack(_ context.Context, chatID string, since time.Time) ([]channel.InboundMsg, error) {
	if err := f.receiveFault(chatID); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []channel.InboundMsg
	if c := f.chats[chatID]; c != nil {
		for _, s := range c.msgs {
			if s.msg.Modified.After(since) {
				out = append(out, s.msg)
			}
		}
	}
	return out, nil
}

// HistoryPage lists one page of the messages of chat modified after since,
// newest first (channel.HistoryPager); pos is the index of the page start.
func (f *Fake) HistoryPage(_ context.Context, chatID string, since time.Time, pos string) ([]channel.InboundMsg, string, error) {
	if err := f.receiveFault(chatID); err != nil {
		return nil, "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.historyPages++
	var all []channel.InboundMsg
	if c := f.chats[chatID]; c != nil {
		for i := len(c.msgs) - 1; i >= 0; i-- {
			if m := c.msgs[i].msg; m.Modified.After(since) {
				all = append(all, m)
			}
		}
	}
	size := f.HistoryPageSize
	if size <= 0 {
		size = fakeHistoryPageSize
	}
	var start int
	if pos != "" {
		var err error
		start, err = strconv.Atoi(pos)
		if err != nil || start < 0 {
			return nil, "", &channel.Rejected{Permanent: true, Err: fmt.Errorf("bad page position %q", pos)}
		}
	}
	if start >= len(all) {
		return nil, "", nil
	}
	end, next := start+min(size, len(all)-start), ""
	if end < len(all) {
		next = strconv.Itoa(end)
	}
	return append([]channel.InboundMsg(nil), all[start:end]...), next, nil
}

// HistoryPages is the number of HistoryPage requests served.
func (f *Fake) HistoryPages() int { f.mu.Lock(); defer f.mu.Unlock(); return f.historyPages }

// PartText is the visible text of a part body: the fake stores it as is.
func (f *Fake) PartText(body string) string { return body }

// SetClock makes the fake's clock start at base (it still advances one
// millisecond per message).
func (f *Fake) SetClock(base time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = func() time.Time { return base.Add(time.Duration(f.seq) * time.Millisecond) }
}

func (f *Fake) Get(_ context.Context, chatID, id string) (channel.InboundMsg, error) {
	if err := f.receiveFault(chatID); err != nil {
		return channel.InboundMsg{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.chats[chatID]; c != nil {
		for _, s := range c.msgs {
			if s.msg.ID == id {
				return s.msg, nil
			}
		}
	}
	return channel.InboundMsg{}, fmt.Errorf("message %s/%s: %w", chatID, id, channel.ErrNotFound)
}

func (f *Fake) CreateChat(_ context.Context, title, key string) (channel.ChatInfo, error) {
	return f.openThread(threadKey{key: key}, title)
}

func (f *Fake) OpenThread(_ context.Context, space, key, title string) (channel.ChatInfo, error) {
	caps := f.Caps()
	if key == "" || (caps.ThreadTopology == channel.ThreadInSpace && space == "") {
		return channel.ChatInfo{}, &channel.Rejected{Permanent: true, Err: fmt.Errorf("thread needs a key and, for nested threads, a space")}
	}
	if caps.ThreadTopology == channel.ThreadStandalone {
		space = ""
	}
	return f.openThread(threadKey{space: space, key: key}, title)
}

func (f *Fake) openThread(key threadKey, title string) (channel.ChatInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.keys[key]; ok {
		return f.chats[id].info, nil
	}
	if len(f.chats) == maxFakeChats {
		return channel.ChatInfo{}, fixtureFull("chats")
	}
	f.seq++
	id := "chat-" + strconv.FormatInt(f.seq, 10)
	info := channel.ChatInfo{ID: id, Title: title, URL: "fake://chat/" + id}
	f.chats[id] = &chat{info: info}
	if key.key != "" {
		f.keys[key] = id
	}
	return info, nil
}

func (f *Fake) RenameChat(_ context.Context, chatID, title string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.chats[chatID]
	if c == nil {
		return &channel.Rejected{Permanent: true, Err: channel.ErrNotFound}
	}
	c.info.Title = title
	return nil
}

func (f *Fake) FetchFile(_ context.Context, ref channel.FileRef, dst string) (channel.FileRef, error) {
	f.mu.Lock()
	data, ok := f.files[ref.Ref]
	f.mu.Unlock()
	if !ok {
		return ref, fmt.Errorf("file %s: %w", ref.Ref, channel.ErrNotFound)
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return ref, err
	}
	ref.Size = int64(len(data))
	return ref, nil
}

func (f *Fake) UploadFile(_ context.Context, src, name string, _ *channel.UploadSession, _ func(channel.UploadSession) error) (channel.FileRef, error) {
	file, err := os.Open(src)
	if err != nil {
		return channel.FileRef{}, err
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxFakeFileBytes+1))
	closeErr := file.Close()
	if readErr != nil {
		return channel.FileRef{}, readErr
	}
	if closeErr != nil {
		return channel.FileRef{}, closeErr
	}
	return f.addFile(name, data)
}

// AddFile registers file content and returns a reference to it.
func (f *Fake) AddFile(name string, data []byte) channel.FileRef {
	ref, err := f.addFile(name, data)
	if err != nil {
		panic(err)
	}
	return ref
}

func (f *Fake) addFile(name string, data []byte) (channel.FileRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.files) == maxFakeFiles || len(data) > maxFakeFileBytes {
		return channel.FileRef{}, fixtureFull("files")
	}
	f.seq++
	ref := "file-" + strconv.FormatInt(f.seq, 10)
	f.files[ref] = append([]byte(nil), data...)
	return channel.FileRef{Kind: channel.FileDoc, Name: name, Size: int64(len(data)), Ref: ref}, nil
}

// PostUser adds a message from the owner typed in the client (no marker).
func (f *Fake) PostUser(chatID, text string, files ...channel.FileRef) channel.InboundMsg {
	return f.add(chatID, channel.InboundMsg{From: Owner, FromName: "Owner", ByOwner: true, Text: text, Files: files})
}

// PostOtherHelper adds a message another helper instance posted as the owner.
func (f *Fake) PostOtherHelper(chatID, text, marker string) channel.InboundMsg {
	m := channel.InboundMsg{From: Owner, FromName: "Owner", ByOwner: true, Text: text}
	if !f.StripMarkers {
		m.Marker = marker
	}
	return f.add(chatID, m)
}

// PostCoworker adds a message from someone other than the owner.
func (f *Fake) PostCoworker(chatID, text string) channel.InboundMsg {
	return f.add(chatID, channel.InboundMsg{From: "coworker", FromName: "Coworker", Text: text})
}

// PostSystem adds a service event.
func (f *Fake) PostSystem(chatID, text string) channel.InboundMsg {
	return f.add(chatID, channel.InboundMsg{Kind: channel.KindSystem, Text: text})
}

// Messages returns a copy of every message in chat, oldest first.
func (f *Fake) Messages(chatID string) []channel.InboundMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []channel.InboundMsg
	if c := f.chats[chatID]; c != nil {
		for _, s := range c.msgs {
			out = append(out, s.msg)
		}
	}
	return out
}

// Chat returns the chat info for id.
func (f *Fake) Chat(id string) (channel.ChatInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.chats[id]
	if !ok {
		return channel.ChatInfo{}, false
	}
	return c.info, true
}

func (f *Fake) store(chatID string, p channel.Part, token string) (channel.InboundMsg, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := channel.InboundMsg{From: Owner, FromName: "Owner", ByOwner: true, Text: p.Body, MentionsOwner: p.Mention}
	if f.caps.Identity == channel.IdentityBot {
		m.From, m.FromName, m.ByOwner = f.caps.SenderID, "Bot", false
	}
	if token != "" && !f.StripMarkers && f.caps.Markers {
		m.Marker = token
	}
	return f.addLocked(chatID, stored{msg: m, own: true})
}

func (f *Fake) add(chatID string, m channel.InboundMsg) channel.InboundMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	msg, err := f.addLocked(chatID, stored{msg: m})
	if err != nil {
		panic(err)
	}
	return msg
}

func (f *Fake) addLocked(chatID string, s stored) (channel.InboundMsg, error) {
	if err := f.checkUpdates(); err != nil {
		return channel.InboundMsg{}, err
	}
	c := f.chats[chatID]
	if c == nil {
		if len(f.chats) == maxFakeChats {
			return channel.InboundMsg{}, fixtureFull("chats")
		}
		c = &chat{info: channel.ChatInfo{ID: chatID, Title: chatID}}
		f.chats[chatID] = c
	}
	if len(c.msgs) == maxFakeChatMessages {
		return channel.InboundMsg{}, fixtureFull("chat messages")
	}
	f.seq++
	s.seq = f.seq
	s.msg.Chat = chatID
	s.msg.ID = "msg-" + strconv.FormatInt(f.seq, 10)
	s.msg.Created = f.now()
	s.msg.Modified = s.msg.Created
	s.msg.Hash = channel.TextHash(s.msg.Text)
	c.msgs = append(c.msgs, s)
	f.recordUpdate(s)
	return s.msg, nil
}

func (f *Fake) checkUpdates() error {
	if f.caps.ReceiveModel != channel.ReceiveThreadPull && len(f.updates) == maxFakeUpdates {
		return fixtureFull("account updates")
	}
	return nil
}

func (f *Fake) recordUpdate(s stored) {
	if f.caps.ReceiveModel != channel.ReceiveThreadPull && !f.hiddenEcho(s) {
		f.updates = append(f.updates, s)
	}
}

func fixtureFull(what string) error {
	return &channel.Rejected{Permanent: true, Err: fmt.Errorf("channeltest: %s limit reached", what)}
}

func (f *Fake) sendFault() func(string, channel.Part) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.SendFault
}

func (f *Fake) receiveFault(stream string) error {
	f.mu.Lock()
	hook := f.ReceiveFault
	f.mu.Unlock()
	if hook == nil {
		return nil
	}
	return hook(stream)
}

var _ channel.Channel = (*Fake)(nil)

type combineMode uint8

const (
	combineProgress combineMode = iota
	combineRecovery
)

func (f *Fake) CombineProgress(parts []channel.Part) (channel.Part, bool) {
	if len(parts) < 2 {
		return channel.Part{}, false
	}
	return f.combineParts(parts, combineProgress)
}

func (f *Fake) CombineRecovery(parts []channel.Part) (channel.Part, bool) {
	return f.combineParts(parts, combineRecovery)
}

func (f *Fake) combineParts(parts []channel.Part, mode combineMode) (channel.Part, bool) {
	if len(parts) == 0 || len(parts) > maxFakeDocEntries {
		return channel.Part{}, false
	}
	var bodies []string
	if mode == combineRecovery {
		bodies = append(bodies, "Recovered history")
	}
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if p.Index != 1 || p.Count != 1 || p.Mention || p.ReplyTo != "" {
			return channel.Part{}, false
		}
		body := p.Body
		if mode == combineRecovery {
			n := 1
			for i+n < len(parts) && parts[i+n] == p {
				n++
			}
			if n > 1 {
				body = fmt.Sprintf("Repeated %d times:\n", n) + body
				i += n - 1
			}
		}
		bodies = append(bodies, body)
	}
	body := strings.Join(bodies, "\n\n")
	caps := f.Caps()
	size := caps.SizeUnit.Count(body)
	if size > caps.PartLimit() {
		return channel.Part{}, false
	}
	return channel.Part{Index: 1, Count: 1, Body: body, Size: size, Hash: channel.TextHash(body)}, true
}

func (f *Fake) RenderQuestionDirectory(ctx context.Context, _ string, questions []channel.PendingQuestion) ([]channel.Part, error) {
	if len(questions) > maxFakeDocEntries {
		return nil, fixtureFull("question directory")
	}
	var text strings.Builder
	for _, q := range questions {
		fmt.Fprintf(&text, "%s %s -> %s\n", q.ID, q.Title, q.MessageID)
	}
	return f.Render(ctx, channel.RichDoc{Label: "Pending question directory", Markdown: text.String()})
}
