package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/provider"
)

const providerSubscriptionPoll = time.Minute

func (r *cliRuntime) startProviderSubscriptions(parent context.Context, now func() time.Time, log io.Writer, stopNetwork func() error) func() error {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan error, 1)
	manager := r.providerManagerWithProbe(r.probeInstalledProvider)
	go func() {
		ticker := time.NewTicker(providerSubscriptionPoll)
		defer ticker.Stop()
		var logErr error
		runProviderSubscriptions(ctx, ticker.C, now, func(ctx context.Context, at time.Time) {
			if err := manager.SyncDue(ctx, at); err != nil && ctx.Err() == nil {
				_, logErr = fmt.Fprintf(log, "Provider subscriptions: %v\n", err)
				if logErr != nil {
					cancel()
				}
			}
		})
		done <- logErr
	}()
	return func() error {
		cancel()
		return errors.Join(<-done, stopNetwork())
	}
}

func runProviderSubscriptions(ctx context.Context, ticks <-chan time.Time, now func() time.Time, attempt func(context.Context, time.Time)) {
	attempt(ctx, now())
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case at, ok := <-ticks:
			if !ok {
				return
			}
			attempt(ctx, at)
		}
	}
}

func (r *cliRuntime) probeInstalledProvider(ctx context.Context, target provider.ProbeModel) (err error) {
	launch := *r
	closePi, err := launch.openPi(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closePi()) }()
	return launch.probe(ctx, target)
}
