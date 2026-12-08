package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
)

// Adapted from cxp origin/main:internal/cli/teams_newcore_store_test.go.
func TestTeamsCoreStorePreparationRefusesMissingPublishedStore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "core.sqlite")
	plan := lease.Plan{FromGen: 1, InPlace: true, Src: path, DB: path}
	if err := prepareTeamsCoreStore(plan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing published store: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty replacement created: %v", err)
	}
}

func TestTeamsCoreStorePublishesOnlyAfterOpeningDatabase(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "failed open"}[corrupt], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "core.sqlite")
			if corrupt {
				if err := os.WriteFile(path, []byte("not a database"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			holder, err := lease.Acquire(context.Background(), lease.Config{Anchor: path, Self: lease.Local("test-host", teamsBootID())})
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Release()
			st, err := openTeamsCoreStore(context.Background(), holder)
			if corrupt {
				if err == nil {
					st.Close()
					t.Fatal("corrupt database opened")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				if _, err := st.Conversations(); err != nil {
					t.Fatal(err)
				}
			}
			info, err := lease.Read(path)
			if err != nil {
				t.Fatal(err)
			}
			if (info.CurrentGen != 0) == corrupt {
				t.Fatalf("database published=%v, failed open=%v", info.CurrentGen != 0, corrupt)
			}
		})
	}
}
