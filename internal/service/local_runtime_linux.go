package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

const localRuntimeCheck = 2 * time.Second

type localRuntimeChanged struct{}

func (localRuntimeChanged) Error() string { return "active pih runtime changed" }
func (localRuntimeChanged) ExitCode() int { return localRestartExit }

func (m *Manager) runLocalChild(ctx context.Context, spec Spec, log io.Writer) error {
	resolve := m.cfg.ResolveRuntime
	if resolve == nil {
		return m.child(ctx, spec, log)
	}
	active, err := resolve(ctx, spec)
	if err != nil {
		return err
	}
	childSpec := spec
	childSpec.Executable = active
	watch := m.cfg.WatchRuntime
	if watch == nil {
		return m.child(ctx, childSpec, log)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- m.child(ctx, childSpec, log) }()
	ticker := time.NewTicker(localRuntimeCheck)
	defer ticker.Stop()
	return watchLocalRuntime(ctx, cancel, done, ticker.C, active, func() (string, error) {
		return watch(ctx, spec)
	}, log)
}

func watchLocalRuntime(ctx context.Context, cancel context.CancelFunc, done <-chan error, ticks <-chan time.Time,
	active string, resolve func() (string, error), log io.Writer) error {
	for {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return <-done
		case <-ticks:
			path, err := resolve()
			if err != nil {
				if _, writeErr := fmt.Fprintf(log, "read active pih runtime: %v\n", err); writeErr != nil {
					cancel()
					return errors.Join(writeErr, <-done)
				}
			} else if path != "" && path != active {
				cancel()
				return errors.Join(localRuntimeChanged{}, <-done)
			}
		}
	}
}
