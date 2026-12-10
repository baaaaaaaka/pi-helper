package engine

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

type s2aReadBack struct {
	channel.Channel
	chat string
}

func (c *s2aReadBack) ReadBack(_ context.Context, chat string, _ time.Time) ([]channel.InboundMsg, error) {
	c.chat = chat
	return nil, nil
}

func TestS2AUnknownSendReadsOriginalChatAfterRebind(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	ch := &s2aReadBack{Channel: e.ch}
	e.ch = ch
	var conv int64
	if err := e.update(func(tx *store.Tx) (err error) {
		conv, err = sweepConversation(tx, "original-chat")
		if err != nil {
			return err
		}
		if _, err := tx.Enqueue(conv, []store.OutMsg{{DeliveryKey: "reply", Kind: store.OutFinal, Body: "reply"}}); err != nil {
			return err
		}
		if _, err := tx.BeginSend(1); err != nil {
			return err
		}
		if err := tx.MarkUnknown(1, "lost send response"); err != nil {
			return err
		}
		return tx.SetChat(conv, "new-chat", "https://example.invalid/new")
	}); err != nil {
		t.Fatal(err)
	}
	e.convs[conv] = &convState{id: conv, chat: "new-chat"}
	e.unknownLoaded = true
	e.noteUnknown(1, e.now().Add(-time.Hour))
	e.resolvePass(t.Context())
	if ch.chat != "original-chat" {
		t.Fatalf("read-back used %q, want original-chat", ch.chat)
	}
}

func TestS2AForkMarkerCannotPublishAfterHistoricalPartWasDropped(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	if err := e.update(func(tx *store.Tx) error {
		parent, err := sweepConversation(tx, "parent")
		if err != nil {
			return err
		}
		child, err := sweepConversation(tx, "child")
		if err != nil {
			return err
		}
		if err := tx.Bind(store.Thread{ConvID: child, ThreadID: "child", ForkParent: parent}); err != nil {
			return err
		}
		e.controlID, err = sweepConversation(tx, "control")
		if err != nil {
			return err
		}
		key := fmt.Sprintf("mirror:parent@c%d:part:1", child)
		if _, err := tx.Enqueue(child, []store.OutMsg{{DeliveryKey: key, Kind: store.OutMirror, Body: "lost history"}}); err != nil {
			return err
		}
		if err := tx.Drop(1, "Graph refused this part"); err != nil {
			return err
		}
		if err := e.enqueueNotice(tx, child, forkMarkBase(child), textForkHistoryDone); err != nil {
			return err
		}
		marker, _, err := tx.Outbox(2)
		if err != nil {
			return err
		}
		if err := e.forkSettled(tx, marker); err != nil {
			return err
		}
		rows, err := tx.ActiveOutbox(parent)
		if len(rows) != 0 {
			t.Errorf("fork published the parent link after a known drop: %+v", rows)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestS2AMirrorOwnershipCacheHasBoundedSize(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	if err := e.mirrorInit(); err != nil {
		t.Fatal(err)
	}
	const maxCached = 1024
	for i := range 2 * maxCached {
		e.mirrorSkipTurnMode(fmt.Sprint(i), true)
	}
	if got := len(e.mirror.skipTurns); got > maxCached {
		t.Fatalf("mirror cache kept %d entries, limit %d", got, maxCached)
	}
}

func TestS2ARemoteTranscriptPublishesCommentaryBeforeFinal(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	path := filepath.Join(t.TempDir(), "shared.jsonl")
	thread := base64.RawURLEncoding.EncodeToString([]byte(path + "\x00shared"))
	tr := s2aProgressTurn(t, e, thread)
	if err := e.mirrorInit(); err != nil {
		t.Fatal(err)
	}
	prefix := `{"type":"session","version":3,"id":"shared","cwd":"/work"}
{"type":"message","id":"user","parentId":null,"message":{"role":"user","content":"request"}}
`
	mapping := fmt.Sprintf(`{"type":"custom","customType":"pih.input","id":"mapped","parentId":"user","data":{"inputId":%q,"entryId":"user","source":"teams"}}`+"\n", tr.TurnKey)
	commentary := `{"type":"message","id":"comment","parentId":"mapped","message":{"role":"assistant","content":"Still working","stopReason":"toolUse"}}
`
	if err := os.WriteFile(path, []byte(prefix+mapping+commentary), 0600); err != nil {
		t.Fatal(err)
	}
	tracker := e.newMirrorTracker(&mirrorFile{src: store.TranscriptSource{ThreadID: thread}}, nil)
	out, err := tracker.ReadPi(t.Context(), path, 1<<20)
	if err != nil || len(out) != 1 || out[0].Kind != transcript.OutputStatus || out[0].Text != "Still working" {
		t.Fatalf("progress before terminal = %+v, err=%v", out, err)
	}
}

func s2aProgressTurn(t *testing.T, e *Engine, thread string) store.Turn {
	t.Helper()
	var tr store.Turn
	if err := e.update(func(tx *store.Tx) (err error) {
		conv, err := sweepConversation(tx, "remote")
		if err != nil {
			return err
		}
		tr, err = sweepTurn(tx, conv, "request")
		if err != nil {
			return err
		}
		if err := tx.MarkStarting(tr.ID, thread); err != nil {
			return err
		}
		return tx.SetTranscriptProgress(tr.ID)
	}); err != nil {
		t.Fatal(err)
	}
	return tr
}
