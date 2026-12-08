package store_test

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store_m01_old"
)

func require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func open(t *testing.T) (*store.Store, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "workflow.sqlite")
	s, err := store.OpenWith(p, store.Options{Now: func() time.Time { return time.Unix(100, 0) }})
	require(t, err)
	t.Cleanup(func() { require(t, s.Close()) })
	_, err = s.Acquire(store.Ident{Host: "one", PID: 1, BootID: "boot"})
	require(t, err)
	return s, p
}

func workflow(t *testing.T, s *store.Store) (session, binding int64) {
	t.Helper()
	require(t, s.Update(func(tx *store.Tx) error {
		id, err := tx.SaveSession(store.Session{Path: "/project/session.jsonl", HeaderID: "daily"})
		if err != nil {
			return err
		}
		session = id
		other, err := tx.SaveSession(store.Session{Path: "/other/session.jsonl", HeaderID: "daily"})
		if err != nil {
			return err
		}
		if id == other {
			return errors.New("ambiguous session identity")
		}
		account, err := tx.SaveAccount(store.Account{Channel: "example", ExternalID: "owner"})
		if err != nil {
			return err
		}
		thread, err := tx.CreateThread("work")
		if err != nil {
			return err
		}
		if err := tx.MoveThread(thread, store.ThreadActive); err != nil {
			return err
		}
		binding, err = tx.Bind(store.Binding{AccountID: account, ThreadID: thread, SessionID: id, ChatID: "chat"})
		return err
	}))
	return session, binding
}

func TestRequestRecoveryDoesNotGrantSecondHandoff(t *testing.T) {
	s, _ := open(t)
	session, binding := workflow(t, s)
	require(t, s.Update(func(tx *store.Tx) error {
		_, err := tx.AdmitWindow(binding, []store.InboundMsg{{ExtMsgID: "msg", Sender: "owner", Kind: "prompt"}}, "cursor")
		if err != nil {
			return err
		}
		in, ok, err := tx.Inbound(binding, "msg")
		require(t, err)
		if !ok {
			t.Fatal("input was not admitted")
		}
		v := store.Input{Key: "intent", Source: "teams", SessionID: session, InboundID: in.ID}
		first, created, err := tx.RequestInput(v)
		require(t, err)
		if !created {
			t.Fatal("first handoff was withheld")
		}
		require(t, tx.MoveInput(first, store.InputHanded, "", ""))
		require(t, tx.MoveInput(first, store.InputUnknown, "", "crash"))
		same, created, err := tx.RequestInput(v)
		require(t, err)
		if same != first || created {
			t.Fatal("unknown input received new handoff")
		}
		v.Key = "different automatic key"
		if _, _, err := tx.RequestInput(v); !errors.Is(err, store.ErrState) {
			t.Fatalf("replacement: %v", err)
		}
		retry, created, err := tx.RetryInput(first, "explicit")
		require(t, err)
		if retry == first || !created {
			t.Fatal("explicit retry did not create a new attempt")
		}
		require(t, tx.MoveInput(retry, store.InputDelivered, "entry", ""))
		return nil
	}))
}

func TestNotificationWaitsForEveryFinalPart(t *testing.T) {
	s, _ := open(t)
	session, binding := workflow(t, s)
	var run, notification int64
	require(t, s.Update(func(tx *store.Tx) error {
		var err error
		run, err = tx.StartRun(store.Run{Key: "run", SessionID: session})
		require(t, err)
		require(t, tx.MoveRun(run, store.RunCompleted, "final-entry", ""))
		_, err = tx.Enqueue(binding, []store.OutMsg{
			{DeliveryKey: "final:1", Kind: store.OutFinal, Part: 1, Parts: 2, HoldRun: run, Body: "one"},
			{DeliveryKey: "final:2", Kind: store.OutFinal, Part: 2, Parts: 2, HoldRun: run, Body: "two"},
			{DeliveryKey: "progress", Kind: store.OutProgress, Body: "progress"},
		})
		require(t, err)
		notification, err = tx.AddNotification(store.Notification{Key: "notice", BindingID: binding, DependencyPrefix: "final:", Kind: "final"})
		return err
	}))
	require(t, s.Update(func(tx *store.Tx) error {
		heads, err := tx.NextSendable(tx.Now())
		require(t, err)
		if len(heads) != 1 || heads[0].DeliveryKey != "progress" {
			t.Fatalf("held finals overtook progress: %+v", heads)
		}
		_, err = tx.BeginSend(heads[0].ID)
		require(t, err)
		require(t, tx.MarkSent(heads[0].ID, "progress-msg"))
		return tx.ReleaseHeldProgress(binding, run)
	}))
	require(t, s.Update(func(tx *store.Tx) error {
		_, err := tx.BeginSend(1)
		require(t, err)
		require(t, tx.MarkSent(1, "one"))
		if err := tx.MoveNotification(notification, store.NotificationSending, 0, ""); !errors.Is(err, store.ErrState) {
			t.Fatalf("notice posted for partial final: %v", err)
		}
		_, err = tx.BeginSend(2)
		require(t, err)
		require(t, tx.MarkSent(2, "two"))
		require(t, tx.MoveNotification(notification, store.NotificationSending, 0, ""))
		return tx.MoveNotification(notification, store.NotificationSent, 0, "")
	}))
}

func TestQuestionClaimHasOneWinner(t *testing.T) {
	s, _ := open(t)
	session, _ := workflow(t, s)
	var id int64
	require(t, s.Update(func(tx *store.Tx) error {
		var err error
		id, err = tx.AddQuestion(store.Question{Key: "ask", SessionID: session}, []store.QuestionOption{{Label: "yes"}, {Label: "no"}})
		return err
	}))
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for _, source := range []store.AnswerSource{store.AnswerTUI, store.AnswerTeams} {
		workers.Go(func() {
			<-start
			results <- s.Update(func(tx *store.Tx) error { return tx.AnswerQuestion(id, source, "yes") })
		})
	}
	close(start)
	workers.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
			continue
		}
		if !errors.Is(err, store.ErrState) {
			t.Fatal(err)
		}
	}
	if winners != 1 {
		t.Fatalf("claims succeeded: %d", winners)
	}
}

type testLease struct{ err error }

func (l *testLease) Check() error  { return l.err }
func (l *testLease) Verify() error { return l.err }

func TestFenceRejectsStaleTransactionsAndExternalWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "handover.sqlite")
	lease := new(testLease)
	openOwner := func(host string) *store.Store {
		s, err := store.OpenWith(path, store.Options{Lease: lease, Now: func() time.Time { return time.Unix(300, 0) }})
		require(t, err)
		t.Cleanup(func() { require(t, s.Close()) })
		_, err = s.Acquire(store.Ident{Host: host})
		require(t, err)
		return s
	}
	a := openOwner("first")
	b := openOwner("second")
	if b.Generation() != a.Generation()+1 {
		t.Fatal("generation did not advance")
	}
	if err := a.Update(func(*store.Tx) error { t.Error("stale write callback ran"); return nil }); !errors.Is(err, store.ErrFenced) {
		t.Fatalf("stale owner write: %v", err)
	}
	if err := a.Fence(); !errors.Is(err, store.ErrFenced) {
		t.Fatalf("stale external write: %v", err)
	}
	require(t, b.Fence())
	lease.err = errors.New("lease lost")
	if err := b.Update(func(*store.Tx) error { t.Error("revoked write callback ran"); return nil }); !errors.Is(err, lease.err) {
		t.Fatalf("revoked write: %v", err)
	}
}
