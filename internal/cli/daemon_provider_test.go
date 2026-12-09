package cli

import (
	"context"
	"testing"
	"time"
)

func TestProviderSubscriptionWorkerUsesDailyTicks(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ticks := make(chan time.Time)
	synced := make(chan time.Time)
	done := make(chan struct{})
	at := time.Unix(3600, 0)
	go func() {
		defer close(done)
		runProviderSubscriptions(ctx, ticks, func() time.Time { return at }, func(_ context.Context, now time.Time) {
			synced <- now
		})
	}()
	if got := <-synced; !got.Equal(at) {
		t.Fatalf("startup sync = %s", got)
	}
	next := at.Add(24 * time.Hour)
	ticks <- next
	if got := <-synced; !got.Equal(next) {
		t.Fatalf("next sync = %s", got)
	}
	cancel()
	<-done
}
