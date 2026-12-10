package engine

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel/channeltest"
	"github.com/baaaaaaaka/pi-helper/internal/core/catalog"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestEngineCatalogText(t *testing.T) {
	t.Parallel()
	c, err := catalog.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		id   catalog.ID
		text string
	}{
		{catalog.ControlHelp, controlHelpText},
		{catalog.ControlAdvancedHelp, controlAdvancedHelpText},
		{catalog.WorkHelp, sessionHelpText},
		{catalog.WorkAdvancedHelp, sessionAdvancedHelpText},
		{catalog.Compacted, textCompacted},
		{"label.user", userDoc("").Label},
		{"label.answer", answerDoc("").Label},
		{"label.status", statusDoc("").Label},
		{"label.helper", answerDoc("").FooterLabel},
		{"footer.finished", answerDoc("").Footer},
		{"render.text-accepted", textAccepted},
		{"render.text-active", textActive},
		{"render.text-duplicate", textDuplicate},
		{"render.text-held", textHeld},
		{"render.text-interrupted", textInterrupted},
		{"render.text-not-started", textNotStarted},
		{"render.text-restarted", textRestarted},
		{"render.text-steer-queued", textSteerQueued},
		{"render.text-trying-to-steer", textTryingToSteer},
		{"render.text-unconfirmed", textUnconfirmed},
		{"render.text-unconfirmed-retried", textUnconfirmedRetried},
	} {
		t.Run(string(entry.id), func(t *testing.T) {
			want, err := c.Format(entry.id)
			if err != nil || entry.text != want {
				t.Fatalf("got %q, want %q (catalog error %v)", entry.text, want, err)
			}
		})
	}
}

func TestEngineCatalogTemplates(t *testing.T) {
	t.Parallel()
	c, err := catalog.New()
	if err != nil {
		t.Fatal(err)
	}
	const (
		label = "sample"
		url   = "https://example.invalid/work"
		cause = "process unavailable"
	)
	check := func(id catalog.ID, args ...any) string {
		t.Helper()
		text, err := c.Format(id, args...)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for _, entry := range []struct {
		name, got, want string
	}{
		{"work chat created", textWorkChatCreated(label, "/tmp/sample"), c.WorkChatCreated(label, "/tmp/sample").Markdown},
		{"local session detected", textLocalDetected(label), check("chat.local-detected", label)},
		{"control ack", textControlAck(17), check("control_qa.control-ack.codex-received-your-control-chat-question", "turn-17")},
		{"fork", textForkIntro(label), check("fork.fork-intro.forked-from-this-chat-continues-a", label, label)},
		{"fork complete", textForkComplete(url), check("fork.fork-complete.fork-complete-open-the-new-codex", url)},
		{"paused with link", freezeText(label, url, time.Hour), check("annotations.freeze-text.this-chat-is-paused-messages-sent",
			"1h", check("annotations.freeze-text.step-1-open-control-chat-2", url), label)},
		{"paused without link", freezeText(label, "", time.Hour), check("annotations.freeze-text.this-chat-is-paused-messages-sent",
			"1h", check("annotations.freeze-text.step-1-open-control-chat"), label)},
		{"reconnecting", textReconnecting(cause, "503"), c.Reconnecting(cause, "503").Markdown},
		{"not started", textNotStartedTurn(cause), check("setuperr.not-started-turn.codex-did-not-start-this-request", cause)},
		{"failed", textFailedTurn(cause), check("setuperr.failed-turn.codex-reported-an-error-and-the", cause)},
	} {
		t.Run(entry.name, func(t *testing.T) {
			if entry.got != entry.want {
				t.Fatalf("got %q, want %q", entry.got, entry.want)
			}
		})
	}
}

func TestReservedGoalReply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := func() time.Time { return time.Unix(1_700_000_000, 0) }
	db, err := store.OpenWith(filepath.Join(t.TempDir(), "core.db"), store.Options{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err = db.Acquire(store.Ident{Host: "test", BootID: "test", PID: 1}); err != nil {
		t.Fatal(err)
	}
	ch := channeltest.New()
	ag := newAgent()
	e, err := New(Config{Store: db, Channel: ch, Agent: ag, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	var conv int64
	if err = db.Update(func(tx *store.Tx) error {
		var err error
		conv, err = tx.CreateConversation(store.NewConversation{Label: "work", Kind: store.KindWork, Channel: "teams", ExtChatID: "chat"})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	want, err := engineCatalog.Render(catalog.Unavailable, "helper goal")
	if err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"helper goal", "helper goal Ship it", "helper goal active", "helper goal pause"} {
		t.Run(text, func(t *testing.T) {
			testGoalReply(t, ctx, e, conv, i+1, text, want.Label+":\n"+want.Markdown)
		})
	}
	if ag.calls("") != 0 {
		t.Fatal("goal called the agent")
	}
}

func testGoalReply(t *testing.T, ctx context.Context, e *Engine, conv int64, index int, text, want string) {
	t.Helper()
	key := turnRef(int64(index))
	var inbound int64
	err := e.st.Update(func(tx *store.Tx) error {
		a, err := tx.AdmitWindow("chat", conv, []store.InboundMsg{
			{ExtMsgID: key, ExtTime: int64(index), Sender: store.SenderOwner, Kind: store.InCommand, Body: text},
		}, key)
		if err == nil && len(a) != 1 {
			t.Fatalf("admitted %d messages", len(a))
		}
		if err == nil {
			inbound = a[0].InboundID
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	e.runWork(ctx, cmdJob{conv: conv, inbound: inbound, text: text}, &convState{id: conv})
	err = e.st.Read(func(tx *store.Tx) error {
		rows, err := tx.PendingOutbox(conv)
		if err != nil {
			return err
		}
		if len(rows) != index || rows[len(rows)-1].Body != want {
			t.Errorf("goal reply %#v, want final part %q", rows, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
