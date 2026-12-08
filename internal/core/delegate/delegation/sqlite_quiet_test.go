package delegation

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkerSQLiteUnchangedReadAndWriteAreQuiet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker.sqlite")
	s, err := OpenWorkerDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Date(2026, 11, 10, 4, 0, 0, 0, time.UTC)
	req := mustRequest(t, now)
	rows, err := s.Append(ctx, req, now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
	if err != nil {
		t.Fatal(err)
	}
	observer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	observer.SetMaxOpenConns(1)
	probe := func() (int64, int64, int64) {
		var changes, version int64
		if err := s.db.QueryRow(`SELECT total_changes()`).Scan(&changes); err != nil {
			t.Fatal(err)
		}
		if err := observer.QueryRow(`PRAGMA data_version`).Scan(&version); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(path + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		return changes, version, st.Size()
	}
	c0, v0, w0 := probe()
	for range 20 {
		if _, err := s.Append(ctx, rows[0], now); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Outbox(ctx, req.RecordID); err != nil {
			t.Fatal(err)
		}
	}
	c1, v1, w1 := probe()
	if c0 != c1 || v0 != v1 || w0 != w1 {
		t.Fatalf("unchanged I/O: changes %d->%d, version %d->%d, WAL %d->%d", c0, c1, v0, v1, w0, w1)
	}
}
