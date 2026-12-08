package store

import "fmt"

type sendOrder int

const (
	foreground sendOrder = iota
	agedRecovery
)

const recoveryFairWaitMS = 2 * 60 * 1000
const sendRetryBackoff = "send retry backoff"

const activeOutbox = `state IN ('queued','sending') AND hold_run IS NULL`
const recoveryOutbox = `kind='mirror' AND progress_group GLOB 'recovery:*'`
const activeSendOrder = `CASE WHEN state='sending' THEN 0 WHEN ` + recoveryOutbox + ` THEN 2 ELSE 1 END`

const sendHead = `SELECT id FROM outbox WHERE binding_id=b.id AND ` + activeOutbox + ` ORDER BY ` + activeSendOrder + `,seq LIMIT 1`
const firstSeq = `SELECT id FROM outbox WHERE binding_id=b.id AND ` + activeOutbox + ` ORDER BY seq LIMIT 1`
const deliveryWaitNoticeKey = `'turn:*:waiting:*:delivery:*'`

const readyHead = `SELECT CASE
 WHEN r.state='queued' AND r.kind='mirror' AND r.progress_group GLOB 'recovery:*'
  AND r.next_attempt_at<=?2 AND r.created_at<=?2-?4 THEN r.id
 WHEN h.next_attempt_at<=?2 THEN h.id
 WHEN h.note='` + sendRetryBackoff + `' THEN
  (SELECT id FROM outbox WHERE binding_id=b.id AND state='queued' AND kind='notice'
   AND hold_run IS NULL AND delivery_key GLOB ` + deliveryWaitNoticeKey + ` AND next_attempt_at<=?2 ORDER BY seq LIMIT 1)
 END id
 FROM bindings b JOIN outbox h ON h.id=(` + sendHead + `)
 LEFT JOIN outbox r ON r.id=CASE ?3 WHEN 1 THEN (` + firstSeq + `) END
 WHERE h.state='queued'`

const dueOutboxSQL = `SELECT ` + outboxColumns + outboxFrom + ` WHERE o.id IN (
 SELECT (` + readyHead + ` AND b.id=active.binding_id) FROM
  (SELECT DISTINCT binding_id FROM outbox WHERE ` + activeOutbox + ` AND binding_id>?1) active
 ) ORDER BY o.binding_id LIMIT ?5`

const readyOutboxSQL = readyHead + ` AND b.id=?1`

func (t *Tx) NextSendable(now int64) ([]Outbox, error) {
	return t.SendablePage(now, 0)
}

func (t *Tx) SendablePage(now, afterBinding int64) ([]Outbox, error) {
	return t.nextSendable(now, afterBinding, foreground)
}

func (t *Tx) NextSendableWithRecovery(now int64) ([]Outbox, error) {
	return t.nextSendable(now, 0, agedRecovery)
}

func (t *Tx) nextSendable(now, afterBinding int64, order sendOrder) ([]Outbox, error) {
	rows, err := t.rows(dueOutboxSQL, afterBinding, now, order, recoveryFairWaitMS, maxPage)
	return list(scanOutbox, rows, err)
}

func (t *Tx) BeginSend(id int64) (string, error) {
	return t.beginSend(id, foreground)
}

func (t *Tx) BeginRecoverySend(id int64) (string, error) {
	return t.beginSend(id, agedRecovery)
}

func (t *Tx) beginSend(id int64, order sendOrder) (string, error) {
	o, err := t.outHead(id)
	if err != nil {
		return "", err
	}
	if o.State != OutQueued || o.HoldRun != 0 || o.NextAttemptAt > t.now {
		return "", fmt.Errorf("%w: outbox %d is not due", ErrState, id)
	}
	ready, ok, err := one(t.row(readyOutboxSQL, o.BindingID, t.now, order, recoveryFairWaitMS), value[*int64])
	if err != nil {
		return "", err
	}
	if !ok || ready == nil || *ready != id {
		return "", fmt.Errorf("%w: outbox %d is not the ready head of binding %d", ErrState, id, o.BindingID)
	}
	tok := t.sendToken(o)
	return tok, t.updateOut(o, OutSending, `attempt=attempt+1,attempt_token=?`, tok)
}
