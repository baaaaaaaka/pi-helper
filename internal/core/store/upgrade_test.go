package store

import "testing"

func TestUpgradeRC3TeamsStore(t *testing.T) {
	t.Parallel()
	st, clock := openTest(t)
	conv := newWork(t, st, "existing-chat")
	var id int64
	var token string
	mustT(t, st.Update(func(tx *Tx) error {
		if _, err := tx.Enqueue(conv, []OutMsg{out("rc3-outbox", OutMirror)}); err != nil {
			return err
		}
		pending, err := tx.PendingOutbox(conv)
		if err != nil {
			return err
		}
		id = pending[0].ID
		token, err = tx.BeginSend(id)
		return err
	}))
	// Undo only migration 16 so the fixture has the rc.3 schema and rows.
	_, err := st.w.Exec("DROP INDEX turns_mirror_owner; ALTER TABLE outbox DROP COLUMN attempt_chat; PRAGMA user_version=15")
	mustT(t, err)
	path := st.path
	mustT(t, st.Release())
	mustT(t, st.Close())
	st = openAt(t, path, clock)
	_, err = st.Acquire(testIdent(100))
	mustT(t, err)
	mustT(t, st.Update(func(tx *Tx) error {
		row, found, err := tx.Outbox(id)
		if err == nil && (!found || row.State != OutSending || row.AttemptToken != token) {
			t.Fatalf("rc.3 pending delivery was changed: %+v", row)
		}
		return err
	}))
}
