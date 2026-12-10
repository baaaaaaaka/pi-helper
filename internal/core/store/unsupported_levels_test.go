package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestUnsupportedLevelsUpgradeFromV14(t *testing.T) {
	t.Parallel()
	const previousVersion = 14
	path := filepath.Join(t.TempDir(), "core.sqlite")
	db, err := sql.Open("sqlite", path)
	mustT(t, err)
	t.Cleanup(func() { db.Close() })
	for _, migration := range migrations[:previousVersion] {
		for _, stmt := range migration {
			_, err := db.Exec(stmt)
			mustT(t, err)
		}
	}
	_, err = db.Exec(fmt.Sprintf("PRAGMA application_id=%d; PRAGMA user_version=%d", ApplicationID, previousVersion))
	mustT(t, err)
	_, err = db.Exec(`INSERT INTO conversations(id,label,kind,channel,state,created_at,updated_at)
VALUES(1,'existing','work','teams','active',1,1)`)
	mustT(t, err)

	c := newClock()
	s := openAt(t, path, c)
	var version int
	mustT(t, s.w.QueryRow(`PRAGMA user_version`).Scan(&version))
	if version != SchemaVersion || countWhere(t, s, `SELECT count(*) FROM conversations WHERE id=1 AND label='existing'`) != 1 {
		t.Fatalf("upgrade changed the existing conversation or left version %d", version)
	}
	_, err = s.Acquire(testIdent(100))
	mustT(t, err)
	mustT(t, s.Update(func(tx *Tx) error {
		return tx.RecordUnsupportedLevel("provider/model", "1", "high")
	}))
	mustT(t, s.Close())
	s = openAt(t, path, c)
	mustT(t, s.Read(func(tx *Tx) error {
		found, err := tx.UnsupportedLevel("provider/model", "1", "high")
		if err == nil && !found {
			t.Error("reopening the upgraded store lost the observation")
		}
		return err
	}))
}

func TestUnsupportedLevelsDuplicateIsNoOp(t *testing.T) {
	t.Parallel()
	s, c := openTest(t)
	record := func(tx *Tx) error {
		return tx.RecordUnsupportedLevel("provider/model", "1", "high")
	}
	mustT(t, s.Update(record))
	first := c.now().UnixMilli()
	var before, after, observed int64
	mustT(t, s.w.QueryRow(`SELECT total_changes()`).Scan(&before))
	c.add(time.Millisecond)
	mustT(t, s.Update(record))
	mustT(t, s.w.QueryRow(`SELECT total_changes()`).Scan(&after))
	mustT(t, s.w.QueryRow(`SELECT observed_at FROM unsupported_levels
WHERE model='provider/model' AND package_version='1' AND level='high'`).Scan(&observed))
	if after != before || observed != first {
		t.Fatalf("duplicate changed rows by %d, observed_at=%d, want %d", after-before, observed, first)
	}
}
