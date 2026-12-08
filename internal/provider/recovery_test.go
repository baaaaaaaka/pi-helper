package provider

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
	"github.com/gofrs/flock"
)

func preparePending(t *testing.T, h *harness) ([]byte, []byte) {
	t.Helper()
	before := modelsFile(t, h.p)
	h.manifest.Version = "2"
	h.manifest.BaseURL = "https://model.example/changed"
	ctx := context.Background()
	plan, err := h.p.Prepare(ctx, "https://fake.example/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlitestate.Open(h.p.configPath, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	result, err := h.p.merge(ctx, db, plan)
	if err != nil || !result.changed() {
		t.Fatalf("merge: %v", err)
	}
	if err := writeStage(h.p.stagePath(), result.data); err != nil {
		t.Fatal(err)
	}
	if err := transaction(ctx, db, func(tx *sql.Tx) error {
		if err := saveLedger(ctx, tx, plan, h.manifest.Origins, result.base); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO pih_provider_publish VALUES(1,?,?,?)`, "fake", result.before, digest(result.data))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return before, result.data
}

func TestRecoverPreparedPublication(t *testing.T) {
	for _, point := range []string{"before rename", "after rename and user edit", "before rename with user edit", "lost stage"} {
		t.Run(point, func(t *testing.T) {
			ctx := context.Background()
			h := newHarness(t)
			h.add(t)
			before, after := preparePending(t, h)
			expected := after
			version := "2"
			var wantErr error
			switch point {
			case "after rename and user edit":
				if err := replaceFile(h.p.stagePath(), h.p.modelsPath); err != nil {
					t.Fatal(err)
				}
				expected = append(bytes.Clone(after), '\n')
			case "before rename with user edit":
				expected = append(bytes.Clone(before), '\n')
				version, wantErr = "1", ErrStale
			case "lost stage":
				if err := os.Remove(h.p.stagePath()); err != nil {
					t.Fatal(err)
				}
				expected = before
				version, wantErr = "1", ErrStale
			}
			if point == "after rename and user edit" || point == "before rename with user edit" {
				if err := os.WriteFile(h.p.modelsPath, expected, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := h.p.Recover(ctx); !errors.Is(err, wantErr) {
				t.Fatalf("recover: %v", err)
			}
			if err := h.p.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(expected, modelsFile(t, h.p)) {
				t.Fatal("recovery overwrote user edits")
			}
			status, err := h.p.Status(ctx, "fake")
			if err != nil || status.Version != version {
				t.Fatalf("ledger %v %v", status, err)
			}
		})
	}
}

func TestSyncRereadsAfterProbeAndRejectsHeldLock(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.add(t)
	h.manifest.Version = "2"
	h.manifest.Models[0].Name = "New name"
	h.p.generate = func(_ context.Context, _ ProbeModel) error {
		data := strings.Replace(string(modelsFile(t, h.p)), "Fake Chat", "User Name", 1)
		return os.WriteFile(h.p.modelsPath, []byte(data), 0600)
	}
	if _, err := h.p.Sync(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(modelsFile(t, h.p), []byte("User Name")) {
		t.Fatal("lost edit made during probe")
	}
	lock := flock.New(h.p.modelsPath + ".pih-lock")
	defer lock.Close()
	if acquired, err := lock.TryLock(); err != nil || !acquired {
		t.Fatalf("lock: %v", err)
	}
	if _, err := h.p.Sync(ctx, "fake"); !errors.Is(err, ErrBusy) {
		t.Fatalf("lock bypassed: %v", err)
	}
}
