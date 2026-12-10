package engine

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/channel/channeltest"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// No write transaction spans I/O: a frozen or slow call inside one would
// hold the store's write lock (a standby could never take over), and a
// callee that writes the store itself would deadlock on the one writer
// connection.

// writerFree tries a real store write. The timeout bounds a regression that
// deadlocks on the caller's transaction; it is not a latency assertion.
func writerFree(st *store.Store, deadline <-chan struct{}) error {
	done := make(chan error, 1)
	go func() {
		done <- st.Update(func(*store.Tx) error { return nil })
	}()
	select {
	case err := <-done:
		return err
	case <-deadline:
		return errors.New("store write blocked while probing an external call")
	}
}

// probeNotifier's Available reads files and may write the store (the CLI
// applies a pending Workflow change there).
type probeNotifier struct {
	st        *store.Store
	deadline  <-chan struct{}
	available int
	cards     int
	err       error
}

func (n *probeNotifier) Available() bool {
	n.available++
	n.err = errors.Join(n.err, writerFree(n.st, n.deadline))
	return true
}

func (n *probeNotifier) Notify(context.Context, channel.OwnerNotice) error {
	n.cards++
	return nil
}

func TestNotifierAvailabilityIsCheckedOutsideTheWriteTransaction(t *testing.T) {
	t.Parallel()
	// Run the notification pump alone. This checks the transaction boundary
	// without starting receivers, senders or unrelated startup notifications.
	st, err := store.Open(filepath.Join(t.TempDir(), "core.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Acquire(store.Ident{Host: "h", PID: 1, BootID: "b"}); err != nil {
		t.Fatal(err)
	}
	defer st.Release()
	n := &probeNotifier{st: st, deadline: testDeadline(t)}
	e, err := New(Config{Store: st, Channel: channeltest.New(), Agent: newAgent(), Notifier: n})
	if err != nil {
		t.Fatal(err)
	}
	// Seed one due notification, so the test also proves the availability
	// result is used by a real delivery, without counting startup cards.
	var conv int64
	if err := e.update(func(tx *store.Tx) error {
		var err error
		conv, err = tx.CreateConversation(store.NewConversation{Label: "control", Kind: store.KindControl, Channel: "teams", ExtChatID: "control"})
		if err != nil {
			return err
		}
		return e.addNotify(tx, pendingNotify{Conv: conv, Key: "boundary-probe", Kind: notifyService, Request: "test", Text: "transaction boundary"})
	}); err != nil {
		t.Fatal(err)
	}
	e.convs[conv] = &convState{id: conv, kind: store.KindControl, chat: "control"}
	e.pumpNotify(context.Background())
	if n.available == 0 || n.cards != 1 {
		t.Fatalf("availability checks=%d, delivered cards=%d; want a checked, delivered notification", n.available, n.cards)
	}
	if n.err != nil {
		t.Fatalf("availability could not write the store outside the engine transaction: %v", n.err)
	}
}
