package asr

import "testing"

func TestASRSQLiteServerRecords(t *testing.T) {
	root := t.TempDir()
	db, err := openServerRecords(root)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exact := serverRecord{Host: "主机", PID: 9007199254740993, ID: "exact/start", OwnerPID: 42, OwnerID: "owner/start"}
	if err := db.put(exact); err != nil {
		t.Fatal(err)
	}
	rows, err := db.page("主机", 0)
	if err != nil || len(rows) != 1 || rows[0] != exact {
		t.Fatalf("records %#v/%v", rows, err)
	}
	var before, after int
	if err = db.QueryRow(`SELECT total_changes()`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		if err = db.put(rows[0]); err != nil {
			t.Fatal(err)
		}
		if _, err = db.page("主机", 0); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.QueryRow(`SELECT total_changes()`).Scan(&after); err != nil || before != after {
		t.Fatal("unchanged process wrote")
	}
	old := rows[0]
	replacement := old
	replacement.ID = "replacement"
	if err = db.put(replacement); err != nil {
		t.Fatal(err)
	}
	if err = db.remove(old); err != nil {
		t.Fatal(err)
	}
	actual, err := db.page("主机", 0)
	if err != nil || len(actual) != 1 || actual[0].ID != "replacement" {
		t.Fatal("stale cleanup removed new process")
	}
	if records, err := db.page("another-host", 0); err != nil || len(records) != 0 {
		t.Fatal("cross-host records")
	}
}
