package app

import (
	"context"
	"errors"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	mailboxInterval    = 5 * time.Second
	mailboxRetention   = 24 * time.Hour
	mailboxExpireEvery = time.Hour
)

type mailboxOwner struct {
	engine *engine.Engine
	store  *store.Store
}

func (m mailboxOwner) SavedCLIResult(ctx context.Context, id string) (out exchange.CLIResult, found bool, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	err = m.store.Read(func(tx *store.Tx) error {
		p, _, err := tx.CLIProgress(id)
		if p.Result != nil {
			out, found = exchange.CLIResult(*p.Result), true
		}
		return err
	})
	return
}

func (m mailboxOwner) ExecuteCLI(ctx context.Context, req exchange.CLIRequest) (exchange.CLIResult, error) {
	if err := m.store.Fence(); err != nil {
		return exchange.CLIResult{}, err
	}
	res, err := m.engine.CLIRequest(ctx, engine.CLIRequest(req))
	return exchange.CLIResult(res), err
}

func (r teamsRuntime) runMailbox(ctx context.Context, notifier *teamsWorkflowNotifier, owner mailboxOwner) {
	mail := notifier.mail
	ticker := time.NewTicker(mailboxInterval)
	defer ticker.Stop()
	var after string
	var nextExpiry time.Time
	for ctx.Err() == nil {
		started := r.log.tickStart("mailbox")
		now := r.now()
		if err := owner.store.Fence(); err != nil {
			r.log.failure("Teams mailbox fence")
		} else {
			if err := notifier.applyPending(); err != nil {
				r.log.failure("Teams Workflow request")
			}
			after = r.drainMailbox(ctx, mail, owner, now, after)
			if !now.Before(nextExpiry) {
				nextExpiry = r.expireMailbox(mail, now)
			}
		}
		r.log.tickEnd("mailbox", &started)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r teamsRuntime) expireMailbox(mail *exchange.Store, now time.Time) time.Time {
	expired, err := mail.Expire(now.Add(-mailboxRetention))
	if err != nil {
		r.log.failure("Teams mailbox expiry")
	}
	if err != nil || len(expired) != 0 {
		return now.Add(mailboxInterval)
	}
	return now.Add(mailboxExpireEvery)
}

func (r teamsRuntime) drainMailbox(ctx context.Context, mail *exchange.Store, owner mailboxOwner, now time.Time, after string) string {
	ids, err := mail.IDs(after)
	if err != nil {
		r.log.failure("Teams mailbox read")
		return ""
	}
	for _, id := range ids {
		if err := owner.store.Fence(); err != nil {
			return ""
		}
		if err := mail.RunCLI(ctx, id, now, owner); err != nil && !errors.Is(err, engine.ErrCLIRetry) {
			r.log.failure("Teams mailbox request")
		}
		after = id
	}
	if len(ids) == 0 {
		return ""
	}
	return after
}
