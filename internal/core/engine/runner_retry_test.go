package engine

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel/channeltest"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestWriterWaitKeepsTurnQueuedAndEnqueuesOneNotice(t *testing.T) {
	t.Parallel()
	s, err := store.Open(filepath.Join(t.TempDir(), "core.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Acquire(store.Ident{Host: "h", PID: 1, BootID: "b"}); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1, 0)
	e, err := New(Config{Store: s, Agent: newAgent(), Channel: channeltest.New(), Timing: ProductionTiming(), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	cs, turn := writerWaitFixture(t, s)
	for range 2 {
		var tr store.Turn
		if err := s.Update(func(tx *store.Tx) error {
			if err := tx.MarkStarting(turn, "session"); err != nil {
				return err
			}
			var err error
			tr, _, err = tx.Turn(turn)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		e.finish(t.Context(), cs, tr, TurnOutcome{Status: StatusFailed, NotStarted: true, ActiveWriter: true}, false)
		if err := s.Read(func(tx *store.Tx) error {
			got, _, err := tx.Turn(turn)
			if err != nil || got.State != store.TurnQueued || got.RetryDeadline != 0 || got.CodexTurnID != "" {
				return fmt.Errorf("queued turn = %+v, error = %v", got, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.OutboxByKeyPrefix(fmt.Sprintf("turn:%d:writer", turn))
	if len(rows) != 1 || err != nil || cs.capWake != now.Add(e.t.CapacityBackoff) {
		t.Fatalf("writer notices = %d, next attempt = %v, error = %v", len(rows), cs.capWake, err)
	}
}

func writerWaitFixture(t *testing.T, s *store.Store) (*convState, int64) {
	t.Helper()
	var conv, turn int64
	if err := s.Update(func(tx *store.Tx) error {
		var err error
		conv, err = tx.CreateConversation(store.NewConversation{Label: "writer", Kind: store.KindWork, Channel: "teams", ExtChatID: "c"})
		if err != nil {
			return err
		}
		rows, err := tx.AdmitWindow("c", conv, []store.InboundMsg{{ExtMsgID: "task", ExtTime: 1, Sender: store.SenderOwner, Kind: store.InPrompt, Body: "task"}}, "1")
		if err == nil {
			turn = rows[0].TurnID
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return &convState{id: conv, label: "writer"}, turn
}
