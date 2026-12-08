package machineregistry

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRegistryCacheSQLiteRoundTripAndQuietReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry.sqlite")
	db, err := OpenCacheDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	v := Cache{SchemaVersion: 1, RegistryKey: "原键", RegistryGeneration: "generation", InboxGeneration: "inbox-generation",
		SlotMessageID: "slot", InboxNextRefreshAt: time.Date(2026, 11, 10, 4, 0, 0, 1, time.UTC), CapabilityFingerprint: "fp"}
	if changed, err := db.Save(v); err != nil || !changed {
		t.Fatalf("initial save changed=%v err=%v", changed, err)
	}
	observer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	observer.SetMaxOpenConns(1)
	probe := func() (int64, int64, int64) {
		var c, v int64
		if err := db.db.QueryRow(`SELECT total_changes()`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		if err := observer.QueryRow(`PRAGMA data_version`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(path + "-wal")
		if os.IsNotExist(err) {
			return c, v, 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return c, v, st.Size()
	}
	c0, v0, w0 := probe()
	for range 30 {
		if changed, err := db.Save(v); err != nil || changed {
			t.Fatalf("same value changed=%v err=%v", changed, err)
		}
		if _, err := db.Load(); err != nil {
			t.Fatal(err)
		}
	}
	c1, v1, w1 := probe()
	if c0 != c1 || v0 != v1 || w0 != w1 {
		t.Fatalf("unchanged I/O changes %d/%d version %d/%d WAL %d/%d", c0, c1, v0, v1, w0, w1)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenCacheDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.Load()
	if err != nil || !sameCache(got, v) {
		t.Fatalf("reopen %+v %v", got, err)
	}
}
