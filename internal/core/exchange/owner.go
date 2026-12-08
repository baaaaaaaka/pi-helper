package exchange

import (
	"context"
	"time"
)

// CLIOwner reads final results and runs or resumes CLI business operations.
// ExecuteCLI durably saves the final result by request ID before returning
// success. The business store owns progress and idempotency by that ID.
type CLIOwner interface {
	SavedCLIResult(context.Context, string) (CLIResult, bool, error)
	ExecuteCLI(context.Context, CLIRequest) (CLIResult, error)
}

// RunCLI is called serially by the leased owner. A saved business result
// survives an exit between execution and publication to the mailbox.
func (s *Store) RunCLI(ctx context.Context, id string, at time.Time, owner CLIOwner) error {
	r, ok, err := s.Request(id)
	if err != nil || !ok {
		return err
	}
	result, found, err := owner.SavedCLIResult(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		result, err = owner.ExecuteCLI(ctx, r)
		if err != nil {
			return err
		}
	}
	return s.Complete(id, result, at)
}
