package store

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"
)

type writeStamp struct {
	dataVersion, totalChanges, walSize int64
}

func stamp(t testing.TB, s *Store, conn *sql.Conn) writeStamp {
	t.Helper()
	var w writeStamp
	mustT(t, conn.QueryRowContext(context.Background(), `PRAGMA data_version`).Scan(&w.dataVersion))
	mustT(t, s.w.QueryRow(`SELECT total_changes()`).Scan(&w.totalChanges))
	st, err := os.Stat(s.Path() + "-wal")
	mustT(t, err)
	w.walSize = st.Size()
	return w
}

func writeObserver(t testing.TB, s *Store) *sql.Conn {
	t.Helper()
	obs, err := sql.Open("sqlite", dsn(s.Path(), fileRead))
	mustT(t, err)
	conn, err := obs.Conn(context.Background())
	mustT(t, err)
	t.Cleanup(func() { mustT(t, conn.Close()); mustT(t, obs.Close()) })
	return conn
}

// This uses the three cxp write-count probes on the Pi admission and mirror APIs.
func TestUnchangedPollAndScanWriteNothing(t *testing.T) {
	s, c := openTest(t)
	binding := newWork(t, s, "repeat")
	v := MirrorCursor{BindingID: binding, Offset: 500, Line: 4, Size: 500, MTime: 77, FileID: "9", State: MirrorTracking}
	session := Session{Path: "/r/a.jsonl", HeaderID: "pi-a", FileID: "9"}
	msgs := []InboundMsg{{ExtMsgID: "p1", ExtTime: 1, Sender: "owner", Kind: "prompt"},
		{ExtMsgID: "e", ExtTime: 2, Sender: "self", Kind: "echo"}}
	outputs := []OutMsg{out("m-1", OutMirror), out("m-2", OutMirror)}
	save := func(tx *Tx) error {
		if _, err := tx.AdmitWindow(binding, msgs, "cursor-1"); err != nil {
			return err
		}
		id, err := tx.SaveSession(session)
		if err != nil {
			return err
		}
		v.SessionID = id
		if err := tx.SaveMirror(v); err != nil {
			return err
		}
		if _, err := tx.Enqueue(binding, outputs); err != nil {
			return err
		}
		return tx.SetMeta("machine_label", "v")
	}
	mustT(t, s.Update(save))
	_, err := s.w.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	mustT(t, err)
	obs := writeObserver(t, s)
	before := stamp(t, s, obs)
	t.Log("sqlite noop probe start")
	const repeats = 50
	for i := 0; i < repeats; i++ {
		c.add(time.Second)
		mustT(t, s.Update(save))
		mustT(t, s.Read(func(tx *Tx) error {
			_, err := tx.NextSendable(tx.Now())
			return err
		}))
	}
	after := stamp(t, s, obs)
	t.Log("sqlite noop probe end")
	if after != before {
		t.Fatalf("unchanged work wrote: before %+v, after %+v", before, after)
	}
	t.Log("sqlite write probe start")
	mustT(t, s.Update(func(tx *Tx) error {
		_, err := tx.AdmitWindow(binding, msgs, "cursor-2")
		return err
	}))
	changed := stamp(t, s, obs)
	t.Log("sqlite write probe end")
	if changed.dataVersion == after.dataVersion || changed.totalChanges == after.totalChanges || changed.walSize == after.walSize {
		t.Fatalf("probes missed real write: before %+v, after %+v", after, changed)
	}
}

func TestReadOnlyTransactionDoesNotWrite(t *testing.T) {
	s, _ := openTest(t)
	obs := writeObserver(t, s)
	before := stamp(t, s, obs)
	mustT(t, s.Read(func(tx *Tx) error {
		_, _, err := tx.Meta("created_at")
		mustT(t, err)
		wantErr(t, tx.SetMeta("machine_label", "other"), ErrReadOnly)
		_, err = tx.CreateThread("write forbidden")
		wantErr(t, err, ErrReadOnly)
		return nil
	}))
	if after := stamp(t, s, obs); after != before {
		t.Fatalf("read changed %v to %v", before, after)
	}
}
