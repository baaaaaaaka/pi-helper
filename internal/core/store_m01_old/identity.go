package store

import (
	"database/sql"
	"errors"
	"fmt"
)

func (t *Tx) Meta(key string) (string, bool, error) {
	return one(t.row(`SELECT value FROM meta WHERE key=?`, key), value[string])
}

// SetMeta stores scalars. Business collections have typed tables.
func (t *Tx) SetMeta(key, value string) error {
	switch key {
	case "created_at", "machine_id", "machine_label", "scope_id", "paused", "paused_reason", "last_installed_tag", "workflow_enabled", "engine_default_model", "engine_default_effort":
		_, err := t.exec(`INSERT INTO meta(key,value) VALUES(?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value WHERE value<>excluded.value`, key, value)
		return err
	default:
		return fmt.Errorf("store: no scalar meta key %q", key)
	}
}

func (s *Store) Meta(key string) (v string, ok bool, err error) {
	err = s.Read(func(t *Tx) error { v, ok, err = t.Meta(key); return err })
	return
}

// saveID avoids a write for an unchanged or already admitted row. Queries in
// this package return no row from RETURNING when their conflict guard fires.
func (t *Tx) saveID(write, read string, args, keys []any) (int64, error) {
	id, err := t.insert(write, args...)
	if errors.Is(err, sql.ErrNoRows) {
		err = t.row(read, keys...).Scan(&id)
	}
	return id, err
}

type Account struct {
	ID                               int64
	Channel, ExternalID, DisplayName string
}

func (t *Tx) SaveAccount(a Account) (int64, error) {
	return t.saveID(`INSERT INTO accounts(channel,external_id,display_name) VALUES(?,?,?)
ON CONFLICT(channel,external_id) DO UPDATE SET display_name=excluded.display_name
WHERE display_name<>excluded.display_name RETURNING id`,
		`SELECT id FROM accounts WHERE channel=? AND external_id=?`,
		[]any{a.Channel, a.ExternalID, a.DisplayName}, []any{a.Channel, a.ExternalID})
}

func (t *Tx) Account(id int64) (Account, bool, error) {
	return one(t.row(`SELECT id,channel,external_id,display_name FROM accounts WHERE id=?`, id), func(sc scanner) (Account, error) {
		var a Account
		err := sc.Scan(&a.ID, &a.Channel, &a.ExternalID, &a.DisplayName)
		return a, err
	})
}

type ThreadKind string

const (
	ThreadWork    ThreadKind = "work"
	ThreadControl ThreadKind = "control"
)

type ThreadState string

const (
	ThreadCreating ThreadState = "creating"
	ThreadActive   ThreadState = "active"
	ThreadParked   ThreadState = "parked"
	ThreadClosed   ThreadState = "closed"
	ThreadHold     ThreadState = "hold"
)

func threadExits(s ThreadState) []ThreadState {
	switch s {
	case ThreadCreating:
		return []ThreadState{ThreadActive, ThreadHold, ThreadClosed}
	case ThreadActive:
		return []ThreadState{ThreadParked, ThreadHold, ThreadClosed}
	case ThreadParked, ThreadHold:
		return []ThreadState{ThreadActive, ThreadClosed}
	}
	return nil
}

type Thread struct {
	ID                          int64
	Label, Model, ThinkingLevel string
	Kind                        ThreadKind
	State                       ThreadState
	CreatedAt                   int64
}

const threadColumns = `id,label,model,thinking_level,kind,state,created_at`
const liveThreadsSQL = `SELECT ` + threadColumns + ` FROM threads WHERE state IN ('creating','active','hold') AND id>? ORDER BY id LIMIT ?`

func scanThread(sc scanner) (Thread, error) {
	var v Thread
	err := sc.Scan(&v.ID, &v.Label, &v.Model, &v.ThinkingLevel, &v.Kind, &v.State, &v.CreatedAt)
	return v, err
}

func (t *Tx) CreateThread(label string) (int64, error) { return t.NewThread(ThreadWork, label) }

func (t *Tx) NewThread(kind ThreadKind, label string) (int64, error) {
	return t.insert(`INSERT INTO threads(kind,label,state,created_at) VALUES(?,?,'creating',?) RETURNING id`, kind, label, t.now)
}

func (t *Tx) Thread(id int64) (Thread, bool, error) {
	return one(t.row(`SELECT `+threadColumns+` FROM threads WHERE id=?`, id), scanThread)
}

func (t *Tx) LiveThreads(after int64) ([]Thread, error) {
	rows, err := t.rows(liveThreadsSQL, after, maxPage)
	return list(scanThread, rows, err)
}

func (t *Tx) MoveThread(id int64, to ThreadState) error {
	return move(t, "threads", id, to, threadExits, `state=?`, to)
}

func (t *Tx) SetThreadModel(id int64, model, level string) error {
	_, err := t.exec(`UPDATE threads SET model=?,thinking_level=? WHERE id=? AND (model<>? OR thinking_level<>?)`, model, level, id, model, level)
	return err
}

type Session struct {
	ID                                 int64
	Path, HeaderID, FileDevice, FileID string
}

func scanSession(sc scanner) (Session, error) {
	var v Session
	err := sc.Scan(&v.ID, &v.Path, &v.HeaderID, &v.FileDevice, &v.FileID)
	return v, err
}

const sessionColumns = `id,path,header_id,file_device,file_id`

// SaveSession keys the canonical path with the session header ID.
func (t *Tx) SaveSession(v Session) (int64, error) {
	return t.saveID(`INSERT INTO sessions(path,header_id,file_device,file_id) VALUES(?,?,?,?)
ON CONFLICT(path,header_id) DO UPDATE SET file_device=excluded.file_device,file_id=excluded.file_id
WHERE file_device<>excluded.file_device OR file_id<>excluded.file_id RETURNING id`,
		`SELECT id FROM sessions WHERE path=? AND header_id=?`,
		[]any{v.Path, v.HeaderID, v.FileDevice, v.FileID}, []any{v.Path, v.HeaderID})
}

func (t *Tx) Session(path, headerID string) (Session, bool, error) {
	return one(t.row(`SELECT `+sessionColumns+` FROM sessions WHERE path=? AND header_id=?`, path, headerID), scanSession)
}

type BindingState string

const (
	BindingActive BindingState = "active"
	BindingClosed BindingState = "closed"
)

func bindingExits(s BindingState) []BindingState {
	if s == BindingActive {
		return []BindingState{BindingClosed}
	}
	return nil
}

type Binding struct {
	ID, AccountID, ThreadID, SessionID int64
	ChatID, ReceiveCursor              string
	State                              BindingState
}

const bindingColumns = `id,account_id,thread_id,COALESCE(session_id,0),chat_id,receive_cursor,state`
const chatBindingSQL = `SELECT ` + bindingColumns + ` FROM bindings WHERE account_id=? AND chat_id=? AND state='active'`
const sessionBindingsSQL = `SELECT ` + bindingColumns + ` FROM bindings WHERE session_id=? AND session_id IS NOT NULL AND state='active' AND id>? ORDER BY id LIMIT ?`

func scanBinding(sc scanner) (Binding, error) {
	var b Binding
	err := sc.Scan(&b.ID, &b.AccountID, &b.ThreadID, &b.SessionID, &b.ChatID, &b.ReceiveCursor, &b.State)
	return b, err
}

func (t *Tx) Bind(b Binding) (int64, error) {
	return t.insert(`INSERT INTO bindings(account_id,thread_id,session_id,chat_id,state) VALUES(?,?,?,?,'active') RETURNING id`,
		b.AccountID, b.ThreadID, nullInt(b.SessionID), b.ChatID)
}

func (t *Tx) ChatBinding(account int64, chat string) (Binding, bool, error) {
	return one(t.row(chatBindingSQL, account, chat), scanBinding)
}

func (t *Tx) SessionBindings(session, after int64) ([]Binding, error) {
	rows, err := t.rows(sessionBindingsSQL, session, after, maxPage)
	return list(scanBinding, rows, err)
}

func (t *Tx) MoveBinding(id int64, to BindingState) error {
	return move(t, "bindings", id, to, bindingExits, `state=?`, to)
}

func (t *Tx) SetBindingSession(id, session int64) error {
	n, err := affected(t.exec(`UPDATE bindings SET session_id=? WHERE id=? AND state='active' AND session_id IS NOT ?`, nullInt(session), id, nullInt(session)))
	if err != nil || n > 0 {
		return err
	}
	var ok bool
	if err := t.row(`SELECT EXISTS(SELECT 1 FROM bindings WHERE id=? AND state='active' AND session_id IS ?)`, id, nullInt(session)).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: binding %d is not active", ErrState, id)
	}
	return nil
}
