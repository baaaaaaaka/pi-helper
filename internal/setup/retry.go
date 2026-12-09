package setup

import (
	"context"
	"errors"
)

const maxStepAttempts = 16

func (t Terminal) retry(ctx context.Context, step, hint string, work func(context.Context) error) error {
	if work == nil {
		return nil
	}
	var err error
	for n := 1; n <= maxStepAttempts; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err = work(ctx)
		if err == nil || !canRetry(ctx, err) {
			return err
		}
		if writeErr := t.Print("%s failed: %v\n%s\n", step, err, hint); writeErr != nil {
			return errors.Join(err, writeErr)
		}
		if n == maxStepAttempts {
			return err
		}
		yes, answerErr := t.YesNo("Retry this step?", "y")
		if !yes || answerErr != nil {
			return errors.Join(err, answerErr)
		}
	}
	return err
}

func canRetry(ctx context.Context, err error) bool {
	var terminalErr terminalReadError
	return ctx.Err() == nil && !errors.Is(err, ErrDeclined) && !errors.As(err, &terminalErr)
}

func (f Flow) addProvider(ctx context.Context, t Terminal) error {
	const label = "Provider package address"
	source, err := t.Required(label)
	if err != nil {
		return err
	}
	for n := 1; n <= maxStepAttempts; n++ {
		err = f.AddProvider(ctx, source)
		if err == nil || !canRetry(ctx, err) {
			return err
		}
		if writeErr := t.Print("Could not add provider package: %v\nEnter a local manifest path, file: URL or HTTP(S) address. Press Enter to return to credential setup.\n", err); writeErr != nil {
			return errors.Join(err, writeErr)
		}
		if n == maxStepAttempts {
			return err
		}
		var answerErr error
		source, answerErr = t.Ask(label, "")
		if source == "" || answerErr != nil {
			return errors.Join(err, answerErr)
		}
	}
	return err
}
