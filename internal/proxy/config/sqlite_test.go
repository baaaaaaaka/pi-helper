package config

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstanceEditAvoidsUnchangedIndexesAndRollsBack(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "config.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	initial := Instance{ID: "i", ProfileID: "old", OwnerToken: "holder", BrokerEpoch: "epoch"}
	if err = st.PutInstance(initial); err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec(`CREATE TRIGGER reject_unchanged_index BEFORE UPDATE OF position,profile_id ON instances
		WHEN NEW.position=OLD.position AND NEW.profile_id=OLD.profile_id BEGIN SELECT RAISE(ABORT,'unchanged index'); END`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Round(0)
	if err = st.ChangeInstance("i", func(v *Instance) error { v.LastSeenAt = now; return nil }); err != nil {
		t.Fatalf("heartbeat updated listing indexes: %v", err)
	}
	if err = st.ChangeInstance("i", func(v *Instance) error { v.ProfileID = "new"; v.SocksPort = 1234; return nil }); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.Instance("i")
	if err != nil || !ok || got.ProfileID != "new" || got.SocksPort != 1234 || !got.LastSeenAt.Equal(now) || got.OwnerToken != "holder" {
		t.Fatalf("lost edit: %#v %v %v", got, ok, err)
	}
	if _, err = st.db.Exec(`CREATE TRIGGER reject_instance_edit BEFORE UPDATE OF socks_port ON instances
		WHEN NEW.socks_port=9999 BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if err = st.ChangeInstance("i", func(v *Instance) error { v.ProfileID = "must roll back"; v.SocksPort = 9999; return nil }); err == nil {
		t.Fatal("accepted injected edit failure")
	}
	got, ok, err = st.Instance("i")
	if err != nil || !ok || got.ProfileID != "new" || got.SocksPort != 1234 {
		t.Fatalf("partial reassociation: %#v %v %v", got, ok, err)
	}
	if err = st.ChangeInstance("missing", func(*Instance) error { t.Fatal("called missing callback"); return nil }); !errors.Is(err, ErrInstanceNotFound) {
		t.Fatalf("missing instance: %v", err)
	}
}

func TestConfigSQLiteQuietWrites(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "config.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	enabled := false
	cfg := Config{
		ProxyEnabled: &enabled,
		Profiles:     []Profile{{ID: "p", Name: "配置", SSHArgs: []string{"-o", "a=b", "-o", "c=d"}}},
		Instances: []Instance{{ID: "i", ProfileID: "p", OwnerToken: "holder", BrokerEpoch: "epoch",
			RecoveryBudget: ProxyRecoveryBudget{RestartAttempts: 7, RequestAttempts: 11, Blocked: true}}},
	}
	if err = st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = st.Load()
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewStore(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = other.Load(); err != nil {
		t.Fatal(err)
	}
	changes := func() int64 {
		var n int64
		if err = st.db.QueryRow(`SELECT total_changes()`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	version := func() int64 {
		var n int64
		if err = other.db.QueryRow(`PRAGMA data_version`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	wal := func() int64 {
		info, err := os.Stat(st.Path() + "-wal")
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	c, d, w := changes(), version(), wal()
	for i := 0; i < 20; i++ {
		if err = st.Save(cfg); err != nil {
			t.Fatal(err)
		}
		if err = st.ChangeInstance("i", func(*Instance) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if _, _, err = st.Instance("i"); err != nil {
			t.Fatal(err)
		}
		if _, err = LoadPathReadOnly(st.Path()); err != nil {
			t.Fatal(err)
		}
	}
	if changes() != c || version() != d || wal() != w {
		t.Fatalf("quiet path wrote: changes=%d/%d version=%d/%d WAL=%d/%d", c, changes(), d, version(), w, wal())
	}
	if _, err = st.db.Exec(`CREATE TRIGGER reject_arg BEFORE INSERT ON ssh_args WHEN NEW.value='bad' BEGIN SELECT RAISE(ABORT,'injected');END`); err != nil {
		t.Fatal(err)
	}
	changed := true
	cfg.ProxyEnabled = &changed
	cfg.Profiles[0].SSHArgs = append(cfg.Profiles[0].SSHArgs, "bad")
	if err = st.Save(cfg); err == nil {
		t.Fatal("accepted injected child failure")
	}
	got, err := other.Load()
	if err != nil || got.ProxyEnabled == nil || *got.ProxyEnabled || len(got.Profiles[0].SSHArgs) != 4 {
		t.Fatalf("partial commit %#v %v", got, err)
	}
	// A late old heartbeat cannot clear a replacement's durable block.
	if err = other.ChangeInstance("i", func(v *Instance) error { v.OwnerToken = "replacement"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err = st.DeleteInstanceWhen("i", func(v Instance) error {
		if v.OwnerToken != "holder" {
			return fmt.Errorf("fenced")
		}
		return nil
	}); err == nil {
		t.Fatal("stale holder deleted replacement")
	}
}

func TestConfigSQLitePointQueryUsesIndex(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "config.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err = st.PutInstance(Instance{ID: "i"}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.db.Query(`EXPLAIN QUERY PLAN SELECT ` + instanceColumns + ` FROM instances WHERE id='i'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c int
		var detail string
		if err = rows.Scan(&a, &b, &c, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, "SCAN instances") {
			t.Fatalf("point lookup scans instances: %s", detail)
		}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkConfigSQLiteHeartbeat(b *testing.B) {
	for _, n := range []int{1, 1000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			st, err := NewStore(filepath.Join(b.TempDir(), "config.sqlite"))
			if err != nil {
				b.Fatal(err)
			}
			defer st.Close()
			if err = st.write(func(tx *sql.Tx) error {
				stmt, err := tx.Prepare(instancePut)
				if err != nil {
					return err
				}
				defer stmt.Close()
				for i := 0; i < n; i++ {
					if _, err = stmt.Exec(append([]any{i}, instanceArgs(Instance{ID: fmt.Sprint(i), OwnerToken: "owner", BrokerEpoch: "epoch"})...)...); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				b.Fatal(err)
			}
			now := time.Now()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				now = now.Add(time.Second)
				if err = st.ChangeInstance("0", func(v *Instance) error { v.LastSeenAt = now; return nil }); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
