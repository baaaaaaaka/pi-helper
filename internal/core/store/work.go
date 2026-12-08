package store

import (
	"database/sql"
	"errors"
	"fmt"
)

type InboundState string

const (
	InboundQueued  InboundState = "queued"
	InboundHeld    InboundState = "held"
	InboundDone    InboundState = "done"
	InboundIgnored InboundState = "ignored"
)

func inboundExits(s InboundState) []InboundState {
	switch s {
	case InboundQueued:
		return []InboundState{InboundHeld, InboundDone, InboundIgnored}
	case InboundHeld:
		return []InboundState{InboundQueued, InboundDone, InboundIgnored}
	}
	return nil
}

type InboundMsg struct {
	ExtMsgID           string
	ExtTime            int64
	Sender, Kind, Body string
}

type Inbound struct {
	InboundMsg
	ID, BindingID, CreatedAt int64
	State                    InboundState
}

const inboundColumns = `id,binding_id,external_id,message_at,sender,kind,body,state,created_at`
const inboundOpenSQL = `SELECT ` + inboundColumns + ` FROM inbound WHERE binding_id=? AND state IN ('queued','held') AND id>? ORDER BY id LIMIT ?`

func scanInbound(sc scanner) (Inbound, error) {
	var v Inbound
	err := sc.Scan(&v.ID, &v.BindingID, &v.ExtMsgID, &v.ExtTime, &v.Sender, &v.Kind, &v.Body, &v.State, &v.CreatedAt)
	return v, err
}

func (t *Tx) AdmitWindow(binding int64, msgs []InboundMsg, cursor string) (int, error) {
	if len(msgs) > maxBatch {
		return 0, ErrLimit
	}
	var active bool
	if err := t.row(`SELECT EXISTS(SELECT 1 FROM bindings WHERE id=? AND state='active')`, binding).Scan(&active); err != nil {
		return 0, err
	}
	if !active {
		return 0, fmt.Errorf("%w: binding %d is not active", ErrState, binding)
	}
	added := 0
	for _, m := range msgs {
		n, err := affected(t.exec(`INSERT INTO inbound(binding_id,external_id,message_at,sender,kind,body,state,created_at)
VALUES(?,?,?,?,?,?,CASE WHEN ?='echo' THEN 'ignored' ELSE 'queued' END,?) ON CONFLICT(binding_id,external_id) DO NOTHING`,
			binding, m.ExtMsgID, m.ExtTime, m.Sender, m.Kind, m.Body, m.Kind, t.now))
		if err != nil {
			return added, err
		}
		added += int(n)
	}
	_, err := t.exec(`UPDATE bindings SET receive_cursor=? WHERE id=? AND receive_cursor<>?`, cursor, binding, cursor)
	return added, err
}

func (t *Tx) Inbound(binding int64, externalID string) (Inbound, bool, error) {
	return one(t.row(`SELECT `+inboundColumns+` FROM inbound WHERE binding_id=? AND external_id=?`, binding, externalID), scanInbound)
}

func (t *Tx) OpenInbound(binding, after int64) ([]Inbound, error) {
	rows, err := t.rows(inboundOpenSQL, binding, after, maxPage)
	return list(scanInbound, rows, err)
}

func (t *Tx) MoveInbound(id int64, to InboundState) error {
	return move(t, "inbound", id, to, inboundExits, `state=?`, to)
}

type InputState string

const (
	InputRequested InputState = "requested"
	InputHanded    InputState = "handed"
	InputDelivered InputState = "delivered"
	InputHandled   InputState = "handled"
	InputUnknown   InputState = "unknown"
	InputCancelled InputState = "cancelled"
	InputFailed    InputState = "failed"
)

func inputExits(s InputState) []InputState {
	switch s {
	case InputRequested:
		return []InputState{InputHanded, InputDelivered, InputHandled, InputUnknown, InputCancelled, InputFailed}
	case InputHanded:
		return []InputState{InputDelivered, InputHandled, InputUnknown, InputCancelled, InputFailed}
	case InputUnknown:
		return []InputState{InputDelivered, InputHandled, InputCancelled, InputFailed}
	}
	return nil
}

type Input struct {
	ID, SessionID, InboundID, RetryOf int64
	Key, Source, EntryID, Note        string
	State                             InputState
	CreatedAt, UpdatedAt              int64
}

const inputColumns = `id,input_key,session_id,COALESCE(inbound_id,0),COALESCE(retry_of,0),source,
 COALESCE(entry_id,''),state,created_at,updated_at,note`
const inputsReconcileSQL = `SELECT ` + inputColumns + ` FROM inputs
WHERE session_id=? AND state IN ('requested','handed','unknown') AND id>? ORDER BY id LIMIT ?`

func scanInput(sc scanner) (Input, error) {
	var v Input
	err := sc.Scan(&v.ID, &v.Key, &v.SessionID, &v.InboundID, &v.RetryOf, &v.Source, &v.EntryID, &v.State, &v.CreatedAt, &v.UpdatedAt, &v.Note)
	return v, err
}

func (t *Tx) Input(id int64) (Input, bool, error) {
	return one(t.row(`SELECT `+inputColumns+` FROM inputs WHERE id=?`, id), scanInput)
}

func (t *Tx) ReconcileInputs(session, after int64) ([]Input, error) {
	rows, err := t.rows(inputsReconcileSQL, session, after, maxPage)
	return list(scanInput, rows, err)
}

// RequestInput persists the intent before any handoff. The returned row may
// already exist. Only a newly inserted request grants a fresh handoff.
func (t *Tx) RequestInput(v Input) (int64, bool, error) {
	v.RetryOf = 0
	return t.requestInput(v)
}

// RetryInput starts a new attempt only after an explicit retry decision.
func (t *Tx) RetryInput(id int64, key string) (int64, bool, error) {
	old, ok, err := t.Input(id)
	if err != nil {
		return 0, false, err
	}
	if !ok {
		return 0, false, missing("input", id)
	}
	switch old.State {
	case InputUnknown, InputFailed, InputCancelled:
		old.RetryOf, old.Key = old.ID, key
		return t.requestInput(old)
	}
	return 0, false, fmt.Errorf("%w: input %d is %s", ErrState, id, old.State)
}

func (t *Tx) requestInput(v Input) (int64, bool, error) {
	n, err := affected(t.exec(`INSERT INTO inputs(input_key,session_id,inbound_id,retry_of,source,state,created_at,updated_at)
VALUES(?,?,?,?,?,'requested',?,?) ON CONFLICT DO NOTHING`,
		v.Key, v.SessionID, nullInt(v.InboundID), nullInt(v.RetryOf), v.Source, t.now, t.now))
	if err != nil {
		return 0, false, err
	}
	var id int64
	err = t.row(`SELECT id FROM inputs WHERE input_key=? AND session_id=? AND inbound_id IS ? AND retry_of IS ? AND source=?`,
		v.Key, v.SessionID, nullInt(v.InboundID), nullInt(v.RetryOf), v.Source).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, fmt.Errorf("%w: input identity conflict", ErrState)
	}
	if err != nil {
		return 0, false, err
	}
	return id, n != 0, nil
}

func (t *Tx) MoveInput(id int64, to InputState, entryID, note string) error {
	return move(t, "inputs", id, to, inputExits, `state=?,entry_id=?,updated_at=?,note=?`, to, nullStr(entryID), t.now, note)
}

type RunState string

const (
	RunStarting    RunState = "starting"
	RunRunning     RunState = "running"
	RunCompleted   RunState = "completed"
	RunFailed      RunState = "failed"
	RunInterrupted RunState = "interrupted"
	RunCancelled   RunState = "cancelled"
)

func runExits(s RunState) []RunState {
	switch s {
	case RunStarting:
		return []RunState{RunRunning, RunCompleted, RunFailed, RunInterrupted, RunCancelled}
	case RunRunning:
		return []RunState{RunCompleted, RunFailed, RunInterrupted, RunCancelled}
	}
	return nil
}

type Run struct {
	ID, SessionID, InputID                        int64
	Key, Model, ThinkingLevel, FinalEntryID, Note string
	State                                         RunState
	NextAttemptAt, StartedAt, UpdatedAt           int64
}

const runColumns = `id,run_key,session_id,COALESCE(input_id,0),state,model,thinking_level,final_entry_id,next_attempt_at,started_at,updated_at,note`
const dueRunsSQL = `SELECT ` + runColumns + ` FROM runs WHERE state IN ('starting','running') AND next_attempt_at<=? AND (next_attempt_at,id)>(?,?) ORDER BY next_attempt_at,id LIMIT ?`

func scanRun(sc scanner) (Run, error) {
	var r Run
	err := sc.Scan(&r.ID, &r.Key, &r.SessionID, &r.InputID, &r.State, &r.Model, &r.ThinkingLevel, &r.FinalEntryID,
		&r.NextAttemptAt, &r.StartedAt, &r.UpdatedAt, &r.Note)
	return r, err
}

func (t *Tx) StartRun(r Run) (int64, error) {
	return t.saveID(`INSERT INTO runs(run_key,session_id,input_id,state,model,thinking_level,next_attempt_at,started_at,updated_at)
VALUES(?,?,?,'starting',?,?,?,?,?) ON CONFLICT(run_key) DO NOTHING RETURNING id`,
		`SELECT id FROM runs WHERE run_key=? AND session_id=? AND input_id IS ?`,
		[]any{r.Key, r.SessionID, nullInt(r.InputID), r.Model, r.ThinkingLevel, r.NextAttemptAt, t.now, t.now},
		[]any{r.Key, r.SessionID, nullInt(r.InputID)})
}

func (t *Tx) Run(id int64) (Run, bool, error) {
	return one(t.row(`SELECT `+runColumns+` FROM runs WHERE id=?`, id), scanRun)
}

type DueCursor struct{ At, ID int64 }

func (t *Tx) DueRuns(now int64, after DueCursor) ([]Run, error) {
	rows, err := t.rows(dueRunsSQL, now, after.At, after.ID, maxPage)
	return list(scanRun, rows, err)
}

func (t *Tx) MoveRun(id int64, to RunState, entryID, note string) error {
	return move(t, "runs", id, to, runExits, `state=?,final_entry_id=?,note=?,updated_at=?`, to, entryID, note, t.now)
}

func (t *Tx) DelayRun(id, at int64) error {
	_, err := t.exec(`UPDATE runs SET next_attempt_at=? WHERE id=? AND state IN ('starting','running') AND next_attempt_at<>?`, at, id, at)
	return err
}
