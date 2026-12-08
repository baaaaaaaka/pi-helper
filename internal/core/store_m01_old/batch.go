package store

import (
	"fmt"
	"strings"
)

const MaxProgressBatch = 16
const MaxRecoveryBatch = maxBatch
const RecoveryGroupPrefix = "recovery:"

func (o Outbox) Recovery() bool {
	return o.Kind == OutMirror && strings.HasPrefix(o.ProgressGroup, RecoveryGroupPrefix)
}

func batchLimit(head Outbox) int {
	if head.Recovery() {
		return MaxRecoveryBatch
	}
	return MaxProgressBatch
}

// ProgressBatchCandidates uses the sequence index because even a settled
// intervening row ends the adjacent window.
func (t *Tx) ProgressBatchCandidates(head Outbox, now int64) ([]Outbox, error) {
	if head.ProgressGroup == "" || head.BatchHead != 0 {
		return nil, nil
	}
	rows, err := t.rows(`SELECT `+outboxColumns+outboxFrom+`
WHERE o.binding_id=? AND o.seq>=? ORDER BY o.seq LIMIT ?`, head.BindingID, head.Seq, batchLimit(head))
	candidates, err := list(scanOutbox, rows, err)
	if err != nil {
		return nil, err
	}
	for i, r := range candidates {
		if !r.canBatchWith(head, now) {
			return candidates[:i], nil
		}
		_, file, err := t.OutboxFile(r.ID)
		if err != nil {
			return nil, err
		}
		if file {
			return candidates[:i], nil
		}
	}
	return candidates, nil
}

func (r Outbox) canBatchWith(head Outbox, now int64) bool {
	return r.State == OutQueued && r.HoldRun == 0 && r.BatchHead == 0 &&
		r.ProgressGroup == head.ProgressGroup && r.Kind == head.Kind && r.Part == 1 &&
		r.Parts == 1 && !r.Mention && r.ReplyTo == "" && r.AppendTo == "" && r.NextAttemptAt <= now
}

// FreezeProgressBatch keeps source parts intact and freezes the transport
// payload and membership so definite rejections retry the same batch.
func (t *Tx) FreezeProgressBatch(rows []Outbox, body string, hash []byte) error {
	if len(rows) == 0 || (len(rows) == 1 && !rows[0].Recovery()) || len(rows) > batchLimit(rows[0]) || body == "" {
		return fmt.Errorf("store: invalid progress batch")
	}
	head, err := t.outHead(rows[0].ID)
	if err != nil {
		return err
	}
	candidates, err := t.ProgressBatchCandidates(head, t.now)
	if err != nil {
		return err
	}
	if len(candidates) < len(rows) {
		return fmt.Errorf("%w: progress batch changed", ErrState)
	}
	for i, r := range rows {
		if candidates[i].ID != r.ID {
			return fmt.Errorf("%w: nonadjacent progress batch", ErrState)
		}
	}
	_, err = t.exec(`UPDATE outbox SET batch_head=?,batch_body=CASE WHEN id=? THEN ? END,
 transport_hash=CASE WHEN id=? THEN ? ELSE transport_hash END WHERE binding_id=? AND seq BETWEEN ? AND ?`,
		head.ID, head.ID, body, head.ID, hash, head.BindingID, head.Seq, candidates[len(rows)-1].Seq)
	return err
}

const heldOutboxSQL = `SELECT id FROM outbox WHERE binding_id=? AND hold_run=? AND state='queued'
 AND hold_run IS NOT NULL ORDER BY seq LIMIT ?`

// ReleaseHeldProgress moves final parts after the transcript prefix committed
// in the same transaction, preserving their delivery keys.
func (t *Tx) ReleaseHeldProgress(binding, run int64) error {
	rows, err := t.rows(heldOutboxSQL, binding, run, maxBatch+1)
	ids, err := list(value[int64], rows, err)
	if err != nil || len(ids) == 0 {
		return err
	}
	last, err := t.LastSeq(binding)
	if err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := t.exec(`UPDATE outbox SET hold_run=NULL,seq=? WHERE id=?`, last+int64(i)+1, id); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tx) HasHeldProgress(binding int64) (bool, error) {
	return value[bool](t.row(`SELECT EXISTS(SELECT 1 FROM outbox WHERE binding_id=? AND hold_run IS NOT NULL AND state='queued')`, binding))
}
