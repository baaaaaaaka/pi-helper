package store

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
)

const (
	OutAck      = "ack"
	OutProgress = "progress"
	OutFinal    = "final"
	OutMirror   = "mirror"
	OutNotice   = "notice"
	OutTitle    = "title"
	OutControl  = "control"
)

type OutState string

const (
	OutQueued  = "queued"
	OutSending = "sending"
	OutSent    = "sent"
	OutUnknown = "unknown"
	OutDropped = "dropped"
)

func outExits(s OutState) []OutState {
	switch s {
	case OutQueued:
		return []OutState{OutSending, OutDropped}
	case OutSending:
		return []OutState{OutSent, OutUnknown, OutQueued, OutDropped}
	case OutUnknown:
		return []OutState{OutSent, OutQueued, OutDropped}
	}
	return nil
}

type OutMsg struct {
	DeliveryKey, AlternateKey, Kind, Body string
	BodyHash                              []byte
	Part, Parts                           int
	Mention                               bool
	ReplyTo, AppendTo, ProgressGroup      string
	HoldRun                               int64
	File                                  *OutFile
}

type Outbox struct {
	OutMsg
	ID, BindingID, Seq, CreatedAt, NextAttemptAt, SentAt int64
	Attempt, BatchHead                                   int64
	AttemptToken, ExtMsgID, Note                         string
	State                                                OutState
}

const outboxColumns = `o.id,o.binding_id,o.delivery_key,o.seq,o.kind,p.part,p.parts,
 COALESCE(o.batch_body,p.body),CASE WHEN o.batch_head=o.id THEN o.transport_hash ELSE p.body_hash END,
 o.mention,o.reply_to,o.append_to,o.progress_group,COALESCE(o.hold_run,0),o.state,
 o.created_at,o.next_attempt_at,COALESCE(o.sent_at,0),COALESCE(o.ext_msg_id,''),o.note,
 o.attempt,COALESCE(o.attempt_token,''),COALESCE(o.batch_head,0)`

const outboxFrom = ` FROM outbox o JOIN outbox_parts p ON p.outbox_id=o.id`

func scanOutbox(sc scanner) (Outbox, error) {
	var o Outbox
	err := sc.Scan(&o.ID, &o.BindingID, &o.DeliveryKey, &o.Seq, &o.Kind, &o.Part, &o.Parts,
		&o.Body, &o.BodyHash, &o.Mention, &o.ReplyTo, &o.AppendTo, &o.ProgressGroup, &o.HoldRun, &o.State,
		&o.CreatedAt, &o.NextAttemptAt, &o.SentAt, &o.ExtMsgID, &o.Note, &o.Attempt, &o.AttemptToken, &o.BatchHead)
	return o, err
}

// Enqueue does not consume a sequence number for a recorded delivery key.
func (t *Tx) Enqueue(binding int64, msgs []OutMsg) (int, error) {
	if len(msgs) > maxBatch {
		return 0, ErrLimit
	}
	n := 0
	for _, m := range msgs {
		if m.DeliveryKey == "" {
			return n, fmt.Errorf("store: outbox message without delivery key")
		}
		exists, err := t.recordedPart(m)
		if err != nil {
			return n, err
		}
		if exists {
			continue
		}
		if err := t.enqueue(binding, m); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (t *Tx) enqueue(binding int64, m OutMsg) error {
	id, err := t.insert(`INSERT INTO outbox(binding_id,delivery_key,seq,kind,mention,reply_to,append_to,progress_group,hold_run,state,created_at,transport_hash)
VALUES(?,?,(SELECT COALESCE(MAX(seq),0)+1 FROM outbox WHERE binding_id=?),?,?,?,?,?,?,'queued',?,?) RETURNING id`,
		binding, m.DeliveryKey, binding, m.Kind, m.Mention, m.ReplyTo, m.AppendTo, m.ProgressGroup, nullInt(m.HoldRun), t.now, m.BodyHash)
	if err != nil {
		return err
	}
	part, parts := m.Part, m.Parts
	if part == 0 {
		part = 1
	}
	if parts == 0 {
		parts = 1
	}
	if _, err := t.exec(`INSERT INTO outbox_parts(outbox_id,binding_id,part,parts,body,body_hash) VALUES(?,?,?,?,?,?)`,
		id, binding, part, parts, m.Body, m.BodyHash); err != nil {
		return err
	}
	if m.File != nil {
		return t.insertOutboxFile(id, *m.File)
	}
	return nil
}

func (t *Tx) Outbox(id int64) (Outbox, bool, error) {
	return one(t.row(`SELECT `+outboxColumns+outboxFrom+` WHERE o.id=?`, id), scanOutbox)
}

func (t *Tx) PendingOutbox(binding int64) ([]Outbox, error) {
	return t.PendingOutboxPage(binding, 0)
}

const pendingOutboxSQL = `SELECT ` + outboxColumns + outboxFrom + `
WHERE o.binding_id=? AND o.seq>? AND o.state IN ('queued','sending','unknown') ORDER BY o.seq LIMIT ?`

func (t *Tx) PendingOutboxPage(binding, after int64) ([]Outbox, error) {
	rows, err := t.rows(pendingOutboxSQL, binding, after, maxPage)
	return list(scanOutbox, rows, err)
}

func (t *Tx) ActiveOutbox(binding int64) ([]Outbox, error) {
	rows, err := t.rows(`SELECT `+outboxColumns+outboxFrom+`
WHERE o.binding_id=? AND o.state IN ('queued','sending') AND o.hold_run IS NULL ORDER BY o.seq LIMIT ?`, binding, maxPage)
	return list(scanOutbox, rows, err)
}

func (t *Tx) HasOtherActiveOutbox(binding, exceptID int64) (bool, error) {
	return value[bool](t.row(`SELECT EXISTS(SELECT 1 FROM outbox
WHERE binding_id=? AND state IN ('queued','sending') AND hold_run IS NULL AND id<>?)`, binding, exceptID))
}

func (t *Tx) PendingQueueReminder(binding, runID int64) (bool, error) {
	return value[bool](t.row(`SELECT EXISTS(SELECT 1 FROM outbox WHERE binding_id=? AND state IN ('queued','sending')
 AND hold_run IS NULL AND delivery_key GLOB ?)`, binding, fmt.Sprintf("turn:%d:waiting:*", runID)))
}

func (t *Tx) LastSeq(binding int64) (int64, error) {
	return value[int64](t.row(`SELECT COALESCE(MAX(seq),0) FROM outbox WHERE binding_id=?`, binding))
}

func (t *Tx) sendToken(o Outbox) string {
	var attempt [16]byte
	binary.BigEndian.PutUint64(attempt[:8], uint64(o.ID))
	binary.BigEndian.PutUint64(attempt[8:], uint64(o.Attempt+1))
	mac := hmac.New(sha256.New, t.seed[:])
	_, _ = mac.Write(attempt[:])
	return hex.EncodeToString(mac.Sum(nil)[:12])
}

func (t *Tx) SeparateConfirmation(id int64) error {
	o, err := t.outHead(id)
	if err != nil {
		return err
	}
	if o.State != OutSending {
		return fmt.Errorf("%w: outbox %d is %s", ErrState, id, o.State)
	}
	_, err = t.exec(`UPDATE outbox SET append_to='' WHERE id=? AND append_to<>''`, id)
	return err
}

func (t *Tx) MarkSent(id int64, extMsgID string) error {
	return t.outMove(id, OutSent, `ext_msg_id=?,sent_at=?,next_attempt_at=0`, nullStr(extMsgID), t.now)
}

func (t *Tx) MarkUnknown(id int64, note string) error {
	return t.outMove(id, OutUnknown, `note=?`, note)
}

func (t *Tx) Requeue(id, at int64) error {
	return t.requeue(id, at, "")
}

func (t *Tx) RequeueAfterSendFailure(id, at int64) error {
	return t.requeue(id, at, sendRetryBackoff)
}

func (t *Tx) requeue(id, at int64, note string) error {
	o, err := t.outHead(id)
	if err != nil {
		return err
	}
	if o.State != OutSending {
		return fmt.Errorf("%w: retry without definitive rejection for outbox %d", ErrState, id)
	}
	return t.updateOut(o, OutQueued, `next_attempt_at=?,attempt_token=NULL,note=?`, at, note)
}

// ResolveAbsent requires authoritative read-back evidence of non-delivery.
func (t *Tx) ResolveAbsent(id int64, attemptToken string, at int64) error {
	o, err := t.outHead(id)
	if err != nil {
		return err
	}
	if o.State != OutUnknown || attemptToken == "" || o.AttemptToken != attemptToken {
		return fmt.Errorf("%w: no matching unknown attempt for outbox %d", ErrState, id)
	}
	return t.updateOut(o, OutQueued, `next_attempt_at=?,attempt_token=NULL,note=''`, at)
}

func (t *Tx) Drop(id int64, note string) error {
	return t.outMove(id, OutDropped, `note=?`, note)
}

func (t *Tx) outHead(id int64) (Outbox, error) {
	o, ok, err := t.Outbox(id)
	if err != nil {
		return Outbox{}, err
	}
	if !ok {
		return Outbox{}, missing("outbox", id)
	}
	if o.BatchHead != 0 && o.BatchHead != id {
		return Outbox{}, fmt.Errorf("%w: outbox %d is a member of %d", ErrState, id, o.BatchHead)
	}
	return o, nil
}

func (t *Tx) outMove(id int64, to OutState, set string, args ...any) error {
	o, err := t.outHead(id)
	if err != nil {
		return err
	}
	return t.updateOut(o, to, set, args...)
}

func (t *Tx) updateOut(o Outbox, to OutState, set string, args ...any) error {
	if !slices.Contains(outExits(o.State), to) {
		return fmt.Errorf("%w: outbox %d: %s to %s", ErrState, o.ID, o.State, to)
	}
	_, err := t.exec(`UPDATE outbox SET state=?,`+set+` WHERE (id=? OR batch_head=?) AND state=?`,
		append(append([]any{to}, args...), o.ID, o.ID, o.State)...)
	return err
}

const reconcileOutboxSQL = `SELECT ` + outboxColumns + outboxFrom + ` WHERE o.state='unknown'
 AND (o.batch_head IS NULL OR o.batch_head=o.id) AND o.id>? ORDER BY o.id LIMIT ?`

const sendingOutboxSQL = `SELECT ` + outboxColumns + outboxFrom + ` WHERE o.state='sending'
 AND (o.batch_head IS NULL OR o.batch_head=o.id) AND o.binding_id>? ORDER BY o.binding_id,o.id LIMIT ?`

func (t *Tx) ReconcileOutbox(after int64) ([]Outbox, error) {
	rows, err := t.rows(reconcileOutboxSQL, after, maxPage)
	return list(scanOutbox, rows, err)
}

func (t *Tx) SendingOutbox(afterBinding int64) ([]Outbox, error) {
	rows, err := t.rows(sendingOutboxSQL, afterBinding, maxPage)
	return list(scanOutbox, rows, err)
}

func (s *Store) UnknownOutbox() (out []Outbox, err error) {
	err = s.Read(func(t *Tx) error { out, err = t.ReconcileOutbox(0); return err })
	return
}
