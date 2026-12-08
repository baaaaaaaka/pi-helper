package skills

import (
	"context"
	"errors"
	"fmt"

	"github.com/gofrs/flock"
)

var ErrOperationBusy = errors.New("skill operation already in progress")

func (m *Manager) withOperationLock(ctx context.Context, fn func() error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	lock := flock.New(m.Store.ConfigPath() + ".operation.lock")
	locked, err := lock.TryLock()
	if err != nil {
		return fmt.Errorf("lock skill operations: %w", err)
	}
	if !locked {
		if err := ctx.Err(); err != nil {
			return err
		}
		return ErrOperationBusy
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}
