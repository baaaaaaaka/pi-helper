package store

import (
	"errors"
	"testing"
)

func TestDeliveryWaitNoticeUsesOnlyLocalBackoff(t *testing.T) {
	for _, local := range []bool{true, false} {
		t.Run(map[bool]string{true: "local-rejection", false: "service-backoff"}[local], func(t *testing.T) {
			s, clock := openTest(t)
			conv := newWork(t, s, "a")
			mustT(t, s.Update(func(tx *Tx) error {
				if _, err := tx.Enqueue(conv, []OutMsg{
					out("turn:1:final:0", OutFinal),
					out("turn:2:final:0", OutFinal),
					out("turn:3:waiting:1:delivery:0", OutNotice),
				}); err != nil {
					return err
				}
				rows, err := tx.ActiveOutbox(conv)
				if err != nil {
					return err
				}
				first, second, reminder := rows[0].ID, rows[1].ID, rows[2].ID
				if _, err := tx.BeginSend(first); err != nil {
					return err
				}
				choose := func(now int64, want int64) {
					t.Helper()
					found, err := tx.NextSendable(now)
					if err != nil || (want == 0 && len(found) != 0) ||
						(want != 0 && (len(found) != 1 || found[0].ID != want)) {
						t.Fatalf("next send=%v %v, want row %d", found, err, want)
					}
				}
				now := clock.now().UnixMilli()
				choose(now, 0)
				at := now + 10_000
				if local {
					if err := tx.RequeueAfterSendFailure(first, at); err != nil {
						return err
					}
					choose(now, reminder)
					if _, err := tx.BeginSend(second); !errors.Is(err, ErrState) {
						t.Fatalf("ordinary final bypassed FIFO: %v", err)
					}
					if _, err := tx.BeginSend(reminder); err != nil {
						return err
					}
					choose(now, 0)
					choose(at, 0)
					if _, err := tx.BeginSend(first); !errors.Is(err, ErrState) {
						t.Fatalf("due retry bypassed an in-flight reminder: %v", err)
					}
					if err := tx.MarkSent(reminder, "reminder"); err != nil {
						return err
					}
				} else {
					if err := tx.Requeue(first, at); err != nil {
						return err
					}
					choose(now, 0)
					if _, err := tx.BeginSend(reminder); !errors.Is(err, ErrState) {
						t.Fatalf("notice bypassed a service retry window: %v", err)
					}
				}
				choose(at, first)
				return nil
			}))
		})
	}
}

func TestRecoveryFairnessDoesNotStarveEitherClass(t *testing.T) {
	s, c := openTest(t)
	conv := newWork(t, s, "fair")
	mustT(t, s.Update(func(tx *Tx) error {
		old := out("old", OutMirror)
		old.ProgressGroup = RecoveryGroupPrefix + "source"
		_, err := tx.Enqueue(conv, []OutMsg{old, out("current", OutFinal)})
		return err
	}))
	mustT(t, s.Update(func(tx *Tx) error {
		rows, err := tx.NextSendableWithRecovery(tx.Now())
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].DeliveryKey != "current" {
			t.Fatal("young recovery delayed live content")
		}
		return nil
	}))
	c.add(3 * 60 * 1000000000)
	mustT(t, s.Update(func(tx *Tx) error {
		ordinary, err := tx.NextSendable(tx.Now())
		if err != nil {
			return err
		}
		if ordinary[0].DeliveryKey != "current" {
			t.Fatal("default scheduling must prefer current")
		}
		if _, err := tx.exec(`UPDATE outbox SET next_attempt_at=? WHERE delivery_key='old'`, tx.Now()+60000); err != nil {
			return err
		}
		delayed, err := tx.NextSendableWithRecovery(tx.Now())
		if err != nil {
			return err
		}
		if len(delayed) != 1 || delayed[0].DeliveryKey != "current" {
			t.Fatal("delayed aged recovery blocked current")
		}
		if _, err := tx.exec(`UPDATE outbox SET next_attempt_at=0 WHERE delivery_key='old'`); err != nil {
			return err
		}
		fair, err := tx.NextSendableWithRecovery(tx.Now())
		if err != nil {
			return err
		}
		if len(fair) != 1 || fair[0].DeliveryKey != "old" {
			t.Fatal("recovery starved")
		}
		if _, err := tx.BeginSend(fair[0].ID); !errors.Is(err, ErrState) {
			t.Fatal("ordinary send bypassed current message", err)
		}
		if _, err := tx.BeginRecoverySend(fair[0].ID); err != nil {
			return err
		}
		if _, err := tx.BeginSend(ordinary[0].ID); !errors.Is(err, ErrState) {
			t.Fatal("in-flight recovery bypassed", err)
		}
		return tx.MarkSent(fair[0].ID, "recovery-first")
	}))
	mustT(t, s.Update(func(tx *Tx) error {
		rows, err := tx.NextSendable(tx.Now())
		if err != nil {
			return err
		}
		if len(rows) != 1 || rows[0].DeliveryKey != "current" {
			t.Fatal("current message lost after fairness")
		}
		return nil
	}))
}
