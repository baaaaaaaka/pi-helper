package fakemodel

import (
	"context"
	"sync"
)

// Barrier lets a test wait for a specific point in a stream and then release it.
type Barrier struct {
	reached  chan struct{}
	released chan struct{}
	arrive   sync.Once
	release  sync.Once
}

func NewBarrier() *Barrier {
	return &Barrier{reached: make(chan struct{}), released: make(chan struct{})}
}

func (*Barrier) step() {}

func (b *Barrier) Wait(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-b.reached:
		return true
	}
}

func (b *Barrier) Release() { b.release.Do(func() { close(b.released) }) }

func (b *Barrier) pause(ctx context.Context) error {
	b.arrive.Do(func() { close(b.reached) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.released:
		return nil
	}
}
