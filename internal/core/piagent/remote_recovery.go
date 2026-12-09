package piagent

import (
	"context"
	"errors"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

func (a *Adapter) LookupRecovery(ctx context.Context, conv int64, thread, key string) (engine.TurnOutcome, bool, bool, error) {
	out, found, lookupErr := a.Lookup(ctx, conv, thread, key)
	if a.cfg.Remote == nil || (lookupErr == nil && found && out.Status != engine.StatusInProgress) {
		return out, found, false, lookupErr
	}
	receipt, accepted, pending, err := a.remoteRecoveryEvidence(key)
	if err != nil {
		return out, found, true, errors.Join(lookupErr, err)
	}
	if pending || !accepted {
		return out, found, pending, lookupErr
	}
	if receipt.Error != "" {
		out, err = notStarted(ctx, errors.New(receipt.Error))
		return out, true, false, err
	}
	if !found {
		if finished, done, err := remoteInputOutcome(ctx, receipt.Disposition); done {
			return finished, true, false, err
		}
	}
	remote, err := a.threadIsRemote(thread)
	if remote || err != nil || lookupErr != nil {
		return out, found, true, errors.Join(lookupErr, err)
	}
	out.Status = engine.StatusInterrupted
	out.Unconfirmed = true
	out.Error = "remote Pi writer changed before the run settled"
	return out, true, false, nil
}

func (a *Adapter) remoteRecoveryEvidence(key string) (exchange.HostReceipt, bool, bool, error) {
	mail := a.cfg.Remote.Mailbox
	// The mailbox commits request removal and receipt insertion together.
	pending, err := mail.HostPending(key)
	if err != nil || pending != "" {
		return exchange.HostReceipt{}, false, pending != "", err
	}
	receipt, accepted, err := mail.HostResult(key)
	if err != nil || !accepted {
		return receipt, accepted, false, err
	}
	return receipt, true, false, nil
}
