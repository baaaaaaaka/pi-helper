package store

import (
	"context"
	"strings"
)

func (t *Tx) recordedPart(m OutMsg) (bool, error) {
	return value[bool](t.row(`SELECT EXISTS(SELECT 1 FROM outbox WHERE delivery_key=? OR
 (delivery_key=? AND EXISTS(SELECT 1 FROM outbox_parts WHERE outbox_id=outbox.id AND body_hash IS ? AND body IS ?)))`,
		m.DeliveryKey, m.AlternateKey, m.BodyHash, m.Body))
}

func (t *Tx) RecordedParts(msgs []OutMsg) (bool, error) {
	if len(msgs) > maxBatch {
		return false, ErrLimit
	}
	for _, m := range msgs {
		yes, err := t.recordedPart(m)
		if err != nil || !yes {
			return false, err
		}
	}
	return len(msgs) > 0, nil
}

const pendingAtLeastSQL = `SELECT count(*) FROM (SELECT id FROM outbox WHERE binding_id=? AND ` + activeOutbox + ` LIMIT ?)`

func (s *Store) PendingAtLeast(binding int64, limit int) (bool, error) {
	if limit < 1 || limit > maxBatch {
		return false, ErrLimit
	}
	n, err := value[int](s.r.QueryRow(pendingAtLeastSQL, binding, limit))
	return n >= limit, err
}

const pendingProgressSQL = `SELECT EXISTS(SELECT 1 FROM outbox WHERE binding_id=? AND ` + activeOutbox + `
 AND (kind='progress' OR progress_group<>'' OR delivery_key LIKE 'turn:%:visible:%' OR delivery_key LIKE 'turn:%:silence:%'))`

func (s *Store) PendingProgress(binding int64) (bool, error) {
	return value[bool](s.r.QueryRow(pendingProgressSQL, binding))
}

func (s *Store) RepresentedRecord(prefix string) (bool, error) {
	var minPart, maxPart, minTotal, maxTotal, count int
	err := s.r.QueryRow(`SELECT COALESCE(MIN(p.part),0),COALESCE(MAX(p.part),0),COALESCE(MIN(p.parts),0),
 COALESCE(MAX(p.parts),0),COUNT(DISTINCT p.part)`+outboxFrom+` WHERE o.delivery_key>=? AND o.delivery_key<?
 AND p.body<>''`, prefix, prefix+"\U0010FFFF").Scan(&minPart, &maxPart, &minTotal, &maxTotal, &count)
	return minPart == 1 && minTotal > 0 && minTotal == maxTotal && maxPart == maxTotal && count == maxTotal, err
}

const outboxTokenSQL = `SELECT ` + outboxColumns + outboxFrom + ` WHERE o.binding_id=? AND o.attempt_token=?
 AND (o.batch_head IS NULL OR o.batch_head=o.id)`

func (t *Tx) OutboxByToken(binding int64, token string) (Outbox, bool, error) {
	return one(t.row(outboxTokenSQL, binding, token), scanOutbox)
}

const byExtSQL = `SELECT EXISTS(SELECT 1 FROM outbox WHERE binding_id=? AND ext_msg_id=?)`
const outHashIDs = `SELECT id FROM outbox WHERE binding_id=? AND transport_hash=? AND created_at>=?
 AND state IN ('sending','sent','unknown') AND (batch_head IS NULL OR batch_head=id)`
const outByHashSQL = `SELECT ` + outboxColumns + outboxFrom + ` WHERE o.id IN (` + outHashIDs + `) ORDER BY o.seq LIMIT ?`

func (t *Tx) IsOwn(binding int64, extID string, hash []byte, since int64) (bool, error) {
	if extID != "" {
		hit, err := value[bool](t.row(byExtSQL, binding, extID))
		if hit || err != nil {
			return hit, err
		}
	}
	if len(hash) == 0 {
		return false, nil
	}
	return value[bool](t.row(`SELECT EXISTS(`+outHashIDs+`)`, binding, hash, since))
}

func (t *Tx) OutboxByHash(binding int64, hash []byte, since int64) ([]Outbox, error) {
	if len(hash) == 0 {
		return nil, nil
	}
	rows, err := t.rows(outByHashSQL, binding, hash, since, maxPage)
	return list(scanOutbox, rows, err)
}

func (t *Tx) SentUnder(prefix string) (bool, error) {
	return value[bool](t.row(`SELECT EXISTS(SELECT 1 FROM outbox WHERE delivery_key>=? AND delivery_key<?
 AND state='sent' AND ext_msg_id IS NOT NULL AND ext_msg_id<>'')`, prefix, prefix+"\U0010FFFF"))
}

func (t *Tx) UnconfirmedUnder(prefix string, kinds ...string) (string, error) {
	if len(kinds) > maxBatch {
		return "", ErrLimit
	}
	q := `SELECT COALESCE(MIN(state),'') FROM outbox WHERE delivery_key>=? AND delivery_key<? AND state IN ('unknown','dropped')`
	args := []any{prefix, prefix + "\U0010FFFF"}
	if len(kinds) > 0 {
		q += ` AND kind IN (?` + strings.Repeat(`,?`, len(kinds)-1) + `)`
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	return value[string](t.row(q, args...))
}

func (t *Tx) ActiveUnder(prefix string) (bool, error) {
	return value[bool](t.row(`SELECT EXISTS(SELECT 1 FROM outbox WHERE delivery_key>=? AND delivery_key<?
 AND state IN ('queued','sending'))`, prefix, prefix+"\U0010FFFF"))
}

func (s *Store) HeldProgressBindings(after int64) ([]int64, error) {
	rows, err := s.r.QueryContext(context.Background(), `SELECT DISTINCT binding_id FROM outbox
WHERE state='queued' AND hold_run IS NOT NULL AND binding_id>? ORDER BY binding_id LIMIT ?`, after, maxPage)
	return list(value[int64], rows, err)
}
