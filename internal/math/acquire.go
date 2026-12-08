package math

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

const (
	defaultAssetTimeout = 2 * time.Minute
	assetRetryDelay     = 10 * time.Minute
)

var errAssetPending = errors.New("math asset acquisition in progress")

type acquisitionState uint8

// State          Event               Next state
// cold           requested           loading
// loading        acquisition ends    ready or failed
// failed         request after delay loading
// ready/failed   shutdown            cold
const (
	assetCold acquisitionState = iota
	assetLoading
	assetReady
	assetFailed
)

type acquisitionPolicy struct {
	ctx     context.Context
	now     func() time.Time
	timeout time.Duration
}

type acquisition[T io.Closer] struct {
	mu      sync.Mutex
	state   acquisitionState
	done    chan struct{}
	value   T
	err     error
	retryAt time.Time
}

func (a *acquisition[T]) get(p acquisitionPolicy, load func(context.Context) (T, error)) (T, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var zero T
	if err := p.ctx.Err(); err != nil {
		return zero, err
	}
	switch a.state {
	case assetReady:
		return a.value, nil
	case assetLoading:
		return zero, errAssetPending
	case assetFailed:
		if p.now().Before(a.retryAt) {
			return zero, a.err
		}
	}
	a.state = assetLoading
	a.done = make(chan struct{})
	go a.load(p, load, a.done)
	return zero, errAssetPending
}

func (a *acquisition[T]) load(p acquisitionPolicy, load func(context.Context) (T, error), done chan struct{}) {
	defer close(done)
	ctx, cancel := context.WithTimeout(p.ctx, p.timeout)
	defer cancel()
	value, err := load(ctx)

	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.err = err
		a.retryAt = p.now().Add(assetRetryDelay)
		a.state = assetFailed
		return
	}
	a.value = value
	a.state = assetReady
}

func (a *acquisition[T]) close() error {
	a.mu.Lock()
	done := a.done
	a.mu.Unlock()
	if done != nil {
		<-done
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var err error
	if a.state == assetReady {
		err = a.value.Close()
	}
	var zero T
	a.value, a.done, a.err, a.state = zero, nil, nil, assetCold
	return err
}
