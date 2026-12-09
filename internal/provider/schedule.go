package provider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	subscriptionInterval = 24 * time.Hour
	subscriptionLimit    = 60 * time.Second
)

// SyncDue checks subscriptions once per day across daemon restarts.
func (p *Manager) SyncDue(ctx context.Context, now time.Time) error {
	due, err := p.dueSubscriptions(ctx, now)
	if err != nil {
		return err
	}
	var failures error
	for _, id := range due {
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		if err := p.syncSubscription(ctx, id, now); err != nil {
			failures = errors.Join(failures, fmt.Errorf("provider %s: %w", id, err))
		}
	}
	return failures
}

func (p *Manager) dueSubscriptions(ctx context.Context, now time.Time) (_ []string, err error) {
	db, err := p.readDB()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var ledger, schedule bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='pih_provider'),
        EXISTS(SELECT 1 FROM sqlite_schema WHERE name='pih_provider_schedule')`).Scan(&ledger, &schedule)
	if err != nil || !ledger {
		return nil, err
	}
	if !schedule {
		return listSubscriptions(ctx, db, `SELECT provider FROM pih_provider WHERE slot=0 ORDER BY provider LIMIT ?`, maxProviders)
	}
	return listSubscriptions(ctx, db, `SELECT provider FROM pih_provider LEFT JOIN pih_provider_schedule USING(provider)
        WHERE slot=0 AND COALESCE(next_attempt_at, 0)<=? ORDER BY provider LIMIT ?`, now.Unix(), maxProviders)
}

func listSubscriptions(ctx context.Context, db *sql.DB, query string, args ...any) (_ []string, err error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var due []string
	for rows.Next() && len(due) < maxProviders {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		due = append(due, id)
	}
	return due, rows.Err()
}

func (p *Manager) syncSubscription(ctx context.Context, id string, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, subscriptionLimit)
	defer cancel()
	claimed, err := p.claimSubscription(ctx, id, now)
	if err != nil || !claimed {
		return err
	}
	_, err = p.Sync(ctx, id)
	return err
}

func (p *Manager) claimSubscription(ctx context.Context, id string, now time.Time) (bool, error) {
	var claimed bool
	err := p.write(ctx, func(db *sql.DB) error {
		if err := p.checkModelsPath(ctx, db, id); err != nil {
			return err
		}
		result, err := db.ExecContext(ctx, `INSERT INTO pih_provider_schedule VALUES(?,?)
            ON CONFLICT(provider) DO UPDATE SET next_attempt_at=excluded.next_attempt_at
            WHERE pih_provider_schedule.next_attempt_at<=?`, id, now.Add(subscriptionInterval).Unix(), now.Unix())
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		claimed = n > 0
		return err
	})
	return claimed, err
}
