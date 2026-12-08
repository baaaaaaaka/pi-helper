package app

import (
	"context"
	"errors"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const teamsOnceCheck = 500 * time.Millisecond

func (r teamsRuntime) runOnce(ctx context.Context, e *engine.Engine, st *store.Store, mail *exchange.Store, gen int64, progress *channelProgress) error {
	cycle, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- r.watchTeamsOnceCycle(cycle, e, mail)
		stop()
	}()
	err := r.publishEngine(cycle, e, st, gen, progress)
	stop()
	cycleErr := <-done
	if errors.Is(err, context.Canceled) {
		return cycleErr
	}
	return errors.Join(err, cycleErr)
}

// Two consecutive checks give work admitted between the store and engine reads
// time to appear before the foreground command exits.
func (r teamsRuntime) watchTeamsOnceCycle(ctx context.Context, e *engine.Engine, mail *exchange.Store) error {
	ticker := time.NewTicker(teamsOnceCheck)
	defer ticker.Stop()
	quiet := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		pending, err := mail.IDs("")
		if err != nil {
			return err
		}
		if len(pending) != 0 || !e.CycleDone() {
			quiet = 0
			continue
		}
		quiet++
		if quiet == 2 {
			return nil
		}
	}
}
