package skills

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/flock"
)

func TestOperationLockReturnsBusyAndHonorsCancellation(t *testing.T) {
	mgr := newTestManager(t)
	lock := flock.New(mgr.Store.ConfigPath() + ".operation.lock")
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	defer lock.Unlock()
	if _, err := mgr.Remove(t.Context(), "missing"); !errors.Is(err, ErrOperationBusy) {
		t.Fatalf("remove while locked = %v, want busy", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := mgr.Remove(ctx, "missing"); !errors.Is(err, context.Canceled) {
		t.Fatalf("remove after cancellation = %v, want canceled", err)
	}
}
