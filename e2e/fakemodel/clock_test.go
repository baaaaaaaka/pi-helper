package fakemodel

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestSlowOutputUsesCancellableDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		if err := pauseFor(t.Context(), time.Second); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(now); elapsed != time.Second {
			t.Fatal(elapsed)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := pauseFor(ctx, time.Hour); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}
