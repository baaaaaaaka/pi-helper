package exchange_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

func TestUpgradeRC3Mailbox(t *testing.T) {
	dir := t.TempDir()
	anchor := filepath.Join(dir, "core.sqlite")
	path := exchange.Path(anchor)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	mustUpgrade(t, err)
	mustUpgrade(t, f.Close())
	db, err := sql.Open("sqlite", path)
	mustUpgrade(t, err)
	seed, err := os.ReadFile("testdata/rc3.sql")
	mustUpgrade(t, err)
	_, err = db.ExecContext(t.Context(), string(seed))
	mustUpgrade(t, err)
	mustUpgrade(t, db.Close())

	reader, err := exchange.OpenReadOnly(anchor)
	mustUpgrade(t, err)
	defer func() { mustUpgrade(t, reader.Close()) }()
	checkUpgradeReceipt(t, reader)

	writer, err := exchange.Open(anchor)
	mustUpgrade(t, err)
	defer func() { mustUpgrade(t, writer.Close()) }()
	checkUpgradeReceipt(t, reader)
	mustUpgrade(t, writer.RecordHostDisposition("accepted", exchange.HostDelivered))
	receipt, ok, err := reader.HostResult("accepted")
	if err != nil || !ok || receipt.Disposition != exchange.HostDelivered {
		t.Fatalf("reader must see the migrated schema: %+v, %v, %v", receipt, ok, err)
	}
	req, ok, err := writer.Request("queued")
	if err != nil || !ok || req.File != filepath.Join(dir, "cli-requests", "queued.d", "photo.png") {
		t.Fatalf("old attachment request: %+v, %v, %v", req, ok, err)
	}
	deliver := func(_ context.Context, req exchange.HostRequest) (exchange.CLIResult, error) {
		if req.SessionPath != "/sessions/work.jsonl" || req.Operation != exchange.HostInput || req.Message != "old request" {
			t.Fatalf("old remote request: %+v", req)
		}
		return exchange.CLIResult{}, nil
	}
	mustUpgrade(t, writer.DeliverHost(t.Context(), "peer", "remote", time.Unix(456, 0), deliver))
}

func checkUpgradeReceipt(t *testing.T, reader *exchange.Store) {
	t.Helper()
	receipt, ok, err := reader.HostResult("accepted")
	if err != nil || !ok || receipt.State != exchange.HandoffAcknowledged ||
		len(receipt.Lines) != 1 || receipt.Lines[0] != "rc.3 receipt" {
		t.Fatalf("old receipt: %+v, %v, %v", receipt, ok, err)
	}
}

func mustUpgrade(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
