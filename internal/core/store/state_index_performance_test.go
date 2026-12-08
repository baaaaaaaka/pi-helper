package store

import (
	"fmt"
	"strings"
	"testing"
)

const oldPendingIndexSQL = `CREATE INDEX outbox_pending ON outbox(conv_id,seq) WHERE state IN ('queued','sending','unknown')`

const pendingStateIndexSQL = `CREATE INDEX outbox_state_counts ON outbox(state) WHERE state IN ('queued','sending','unknown')`

const pendingCountAggregateSQL = pendingOutboxCountsSQL

func BenchmarkPendingCountAggregate(b *testing.B) {
	s := benchmarkEngineStore(b)
	if err := s.Update(func(tx *Tx) error {
		_, err := tx.exec(`WITH RECURSIVE n(x) AS(SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<100000) INSERT INTO outbox(conv_id,delivery_key,seq,kind,body,state,created_at) SELECT 1,'a-'||x,x,'progress',?,'queued',1 FROM n`, strings.Repeat("x", 1024))
		return err
	}); err != nil {
		b.Fatal(err)
	}
	for _, aggregate := range []bool{false, true} {
		b.Run(fmt.Sprint(aggregate), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if aggregate {
					var q, sending, u int
					if err := s.r.QueryRow(pendingCountAggregateSQL).Scan(&q, &sending, &u); err != nil || q != 100000 {
						b.Fatal(q, err)
					}
				} else {
					if _, err := s.countByState(`SELECT state,COUNT(*) FROM outbox WHERE state IN ('queued','sending','unknown') GROUP BY state`); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func BenchmarkPendingStateIndexWrites(b *testing.B) {
	for _, batch := range []int{1, 100} {
		for _, mode := range []string{"baseline", "state", "cover-pending"} {
			b.Run(fmt.Sprintf("batch-%d/%s", batch, mode), func(b *testing.B) {
				s := benchmarkEngineStore(b)
				restoreOldPendingIndex(b, s)
				if _, err := s.w.Exec(`DROP INDEX IF EXISTS outbox_state_counts`); err != nil {
					b.Fatal(err)
				}
				if mode == "state" {
					if _, err := s.w.Exec(pendingStateIndexSQL); err != nil {
						b.Fatal(err)
					}
				}
				if mode == "cover-pending" {
					if _, err := s.w.Exec(`DROP INDEX outbox_pending`); err != nil {
						b.Fatal(err)
					}
					if _, err := s.w.Exec(`CREATE INDEX outbox_pending ON outbox(conv_id,seq,state) WHERE state IN ('queued','sending','unknown')`); err != nil {
						b.Fatal(err)
					}
				}
				if err := s.Update(func(tx *Tx) error {
					_, err := tx.exec(`WITH RECURSIVE n(x) AS(SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<1000) INSERT INTO outbox(conv_id,delivery_key,seq,kind,body,state,created_at) SELECT 1,'w-'||x,x,'progress',?,'queued',1 FROM n`, strings.Repeat("x", 1024))
					return err
				}); err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					state := OutSending
					if i%2 == 1 {
						state = OutQueued
					}
					if err := s.Update(func(tx *Tx) error {
						_, err := tx.exec(`UPDATE outbox SET state=? WHERE id<=?`, state, batch)
						return err
					}); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func restoreOldPendingIndex(t testing.TB, s *Store) {
	t.Helper()
	if _, err := s.w.Exec("DROP INDEX outbox_pending; " + oldPendingIndexSQL); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkPendingIndexEnqueue(b *testing.B) {
	for _, mode := range []string{"baseline", "cover-pending"} {
		b.Run(mode, func(b *testing.B) {
			s := benchmarkEngineStore(b)
			if mode == "baseline" {
				restoreOldPendingIndex(b, s)
			}
			body := strings.Repeat("x", 1024)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := s.Update(func(tx *Tx) error {
					_, err := tx.Enqueue(1, []OutMsg{{DeliveryKey: fmt.Sprint(i), Kind: OutProgress, Body: body}})
					return err
				}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkPendingIndexBuildAndSize(b *testing.B) {
	const newIndex = "CREATE INDEX outbox_pending ON outbox(conv_id,seq,state) WHERE state IN ('queued','sending','unknown')"
	for _, tc := range []struct {
		name, prepare, build string
	}{
		{"state-counts", "DROP INDEX IF EXISTS outbox_state_counts", pendingStateIndexSQL},
		{"replacement", "DROP INDEX outbox_pending; " + oldPendingIndexSQL, "DROP INDEX outbox_pending; " + newIndex},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s := benchmarkEngineStore(b)
			restoreOldPendingIndex(b, s)
			seedPendingIndexBuild(b, s)
			var delta int64
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				execIndexBuild(b, s, tc.prepare)
				before := pendingIndexBytes(b, s)
				b.StartTimer()
				execIndexBuild(b, s, "BEGIN IMMEDIATE; "+tc.build+"; COMMIT")
				b.StopTimer()
				delta = pendingIndexBytes(b, s) - before
			}
			b.ReportMetric(float64(delta), "index-B")
		})
	}
}

func seedPendingIndexBuild(b *testing.B, s *Store) {
	b.Helper()
	const rows = 100_000
	if err := s.Update(func(tx *Tx) error {
		_, err := tx.exec(`WITH RECURSIVE n(x) AS(SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<?)
INSERT INTO outbox(conv_id,delivery_key,seq,kind,body,state,created_at)
SELECT 1,'r-'||x,x,'progress',?,'queued',1 FROM n`, rows, strings.Repeat("x", 1024))
		return err
	}); err != nil {
		b.Fatal(err)
	}
}

func pendingIndexBytes(b *testing.B, s *Store) int64 {
	b.Helper()
	var bytes int64
	if err := s.w.QueryRow(`SELECT (p.page_count - f.freelist_count) * s.page_size
FROM pragma_page_count p, pragma_freelist_count f, pragma_page_size s`).Scan(&bytes); err != nil {
		b.Fatal(err)
	}
	return bytes
}

func execIndexBuild(b *testing.B, s *Store, statement string) {
	b.Helper()
	if _, err := s.w.Exec(statement); err != nil {
		b.Fatal(err)
	}
}
