package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	corestore "github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// openTeamsCoreStore publishes the lease only after the database is ready.
// In particular a fresh install must create its database before activation,
// so an interrupted open cannot publish a nonexistent predecessor.
func openTeamsCoreStore(ctx context.Context, holder *lease.Holder) (*corestore.Store, error) {
	plan := holder.Plan()
	if err := verifyOwner(ctx, holder); err != nil {
		return nil, err
	}
	if err := prepareTeamsCoreStore(plan); err != nil {
		return nil, err
	}
	// A cross-host copy can take longer than the current lease validity.
	if err := verifyOwner(ctx, holder); err != nil {
		return nil, err
	}
	st, err := corestore.OpenWith(plan.DB, corestore.Options{Lease: holder, RequireExisting: plan.FromGen != 0})
	if err != nil {
		return nil, fmt.Errorf("open Teams core store: %w", err)
	}
	if err := holder.Activate(); err != nil {
		return nil, errors.Join(err, st.Close())
	}
	return st, nil
}

func verifyOwner(ctx context.Context, holder *lease.Holder) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return holder.Verify()
}

func prepareTeamsCoreStore(plan lease.Plan) error {
	if !plan.InPlace {
		if err := corestore.CopySnapshot(plan.Src, plan.DB); err != nil {
			return fmt.Errorf("take over the Teams core store: %w", err)
		}
		return nil
	}
	if plan.FromGen != 0 {
		if _, err := os.Stat(plan.DB); err != nil {
			return fmt.Errorf("previous Teams core store is unavailable: %w", err)
		}
	}
	return nil
}

func teamsBootID() string {
	if runtime.GOOS != "linux" {
		return teamsOSBootID()
	}
	raw, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(raw))
}
