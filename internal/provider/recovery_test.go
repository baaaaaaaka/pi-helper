package provider

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
	"github.com/gofrs/flock"
)

func TestProviderWritersShareConfigLock(t *testing.T) {
	h := newHarness(t)
	other := alternateModelsPath(t, h.p)
	err := h.p.write(t.Context(), func(*sql.DB) error {
		return other.Recover(t.Context())
	})
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second writer acquired shared configuration: %v", err)
	}
}

func TestRecoverKeepsPublicationForDifferentModelsPath(t *testing.T) {
	h := newHarness(t)
	h.add(t)
	_, after := preparePending(t, h)
	other := alternateModelsPath(t, h.p)
	if err := other.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := modelsFile(t, h.p); !bytes.Equal(got, after) {
		t.Fatal("publication for original models path was lost")
	}
	if _, err := os.Stat(other.modelsPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery wrote to the wrong directory: %v", err)
	}
}

func TestReplaceModelsPreservesEditAfterDigestRead(t *testing.T) {
	h := newHarness(t)
	h.add(t)
	before, after := preparePending(t, h)
	edited := append(bytes.Clone(before), '\n')
	if err := os.WriteFile(h.p.modelsPath, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	err := replaceModels(exchangeModels, h.p.stagePath(), h.p.modelsPath, digest(before), digest(after))
	if !errors.Is(err, ErrStale) || !bytes.Equal(modelsFile(t, h.p), edited) {
		t.Fatalf("late edit was not preserved: %v", err)
	}
}

func TestRecoverRestoresEditDisplacedDuringReplacement(t *testing.T) {
	h := newHarness(t)
	h.add(t)
	before, _ := preparePending(t, h)
	edited := append(bytes.Clone(before), '\n')
	if err := os.WriteFile(h.p.modelsPath, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	candidate := h.p.stagePath() + ".swap"
	if err := os.Link(h.p.stagePath(), candidate); err != nil {
		t.Fatal(err)
	}
	if err := exchangeModels(candidate, h.p.modelsPath); err != nil {
		t.Fatal(err)
	}
	if err := h.p.Recover(t.Context()); !errors.Is(err, ErrStale) || !bytes.Equal(modelsFile(t, h.p), edited) {
		t.Fatalf("displaced edit was not restored: %v", err)
	}
	if err := h.p.Recover(t.Context()); err != nil {
		t.Fatalf("stale journal still blocks recovery: %v", err)
	}
}

func alternateModelsPath(t *testing.T, p *Manager) Manager {
	t.Helper()
	other := *p
	other.modelsPath = filepath.Join(t.TempDir(), "models.json")
	return other
}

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
	// An alternate spelling of the same target must reuse the held lock.
	sep := string(filepath.Separator)
	journalPath := filepath.Dir(h.p.modelsPath) + sep + "." + sep + filepath.Base(h.p.modelsPath)
	if err := transaction(ctx, db, func(tx *sql.Tx) error {
		if err := saveLedger(ctx, tx, plan, h.manifest.Origins, result.base); err != nil {
			return err
		}
		return savePublication(ctx, tx, journalPath, "fake", result.before, digest(result.data))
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

func TestFirstPublicationRecoversAfterInPlaceEdit(t *testing.T) {
	h := newHarness(t)
	plan, err := h.p.Prepare(t.Context(), "https://fake.example/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	err = h.p.write(t.Context(), func(db *sql.DB) error {
		result, err := h.p.merge(t.Context(), db, plan)
		if err != nil {
			return err
		}
		if err := writeStage(h.p.stagePath(), result.data); err != nil {
			return err
		}
		if err := transaction(t.Context(), db, func(tx *sql.Tx) error {
			if err := saveLedger(t.Context(), tx, plan, h.manifest.Origins, result.base); err != nil {
				return err
			}
			return savePublication(t.Context(), tx, h.p.modelsPath, "fake", "", digest(result.data))
		}); err != nil {
			return err
		}
		return os.Link(h.p.stagePath(), h.p.modelsPath)
	})
	if err != nil {
		t.Fatal(err)
	}
	edited := append(modelsFile(t, h.p), '\n')
	if err := os.WriteFile(h.p.modelsPath, edited, 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.p.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := modelsFile(t, h.p); !bytes.Equal(got, edited) {
		t.Fatal("recovery lost the in-place edit")
	}
	if status, err := h.p.Status(t.Context(), "fake"); err != nil || status.Version != "1" {
		t.Fatalf("recovered provider = %+v, %v", status, err)
	}
}

func TestUnsupportedExchangeReleasesJournal(t *testing.T) {
	h := newHarness(t)
	h.add(t)
	before, _ := preparePending(t, h)
	h.p.exchange = func(string, string) error { return errors.ErrUnsupported }
	if err := h.p.Recover(t.Context()); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("recovery error = %v", err)
	}
	if err := h.p.Recover(t.Context()); err != nil {
		t.Fatalf("unsupported exchange left a blocking journal: %v", err)
	}
	if got := modelsFile(t, h.p); !bytes.Equal(got, before) {
		t.Fatal("unsupported exchange modified models.json")
	}
}
