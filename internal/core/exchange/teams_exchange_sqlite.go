// Package exchange stores requests and receipts outside the leased business database.
package exchange

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	batchSize      = 128
	maxResultLines = 4096
)

const exchangeDDL = `
CREATE TABLE requests(
	id TEXT PRIMARY KEY CHECK(id<>''),op TEXT NOT NULL,selector TEXT NOT NULL,chat_id TEXT NOT NULL,
	history INTEGER NOT NULL,activate INTEGER NOT NULL,force INTEGER NOT NULL,file TEXT NOT NULL,message TEXT NOT NULL,
	host TEXT NOT NULL DEFAULT '',session_path TEXT NOT NULL DEFAULT '',session_id TEXT NOT NULL DEFAULT '',
	handoff_state TEXT NOT NULL DEFAULT 'pending' CHECK(handoff_state IN ('pending','started'))
);
CREATE INDEX request_host ON requests(host,id);
CREATE TABLE results(
	id TEXT PRIMARY KEY,error TEXT NOT NULL,completed_at INTEGER NOT NULL,lines_present INTEGER NOT NULL,
	handoff_state TEXT NOT NULL CHECK(handoff_state IN ('','acknowledged','unknown'))
);
CREATE INDEX result_expiry ON results(completed_at,id);
CREATE TABLE result_lines(request_id TEXT NOT NULL REFERENCES results(id) ON DELETE CASCADE,position INTEGER NOT NULL,text TEXT NOT NULL,PRIMARY KEY(request_id,position));
CREATE TABLE workflow(id INTEGER PRIMARY KEY CHECK(id=1),revision TEXT NOT NULL,enabled INTEGER NOT NULL,file TEXT NOT NULL);`

// CLIRequest carries the request ID and arguments for the owner.
type CLIRequest struct {
	ID, Op, Selector, ChatID string
	History, Activate, Force bool
	File, Message            string
}

// CLIResult preserves the order of the response lines.
type CLIResult struct {
	Lines []string
	Error string
}

type WorkflowRequest struct {
	Enabled        bool
	WebhookURLFile string
}

const exchangeRequestInsert = `INSERT INTO requests(id,op,selector,chat_id,history,activate,force,file,message)
 SELECT ?,?,?,?,?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM results WHERE id=?)`

func exchangeRequestArgs(r CLIRequest) []any {
	return []any{r.ID, r.Op, r.Selector, r.ChatID, r.History, r.Activate, r.Force, r.File, r.Message, r.ID}
}

func (s *Store) Submit(r CLIRequest) error {
	return s.submit(r.ID, exchangeRequestInsert, exchangeRequestArgs(r)...)
}

func (s *Store) submit(id, statement string, args ...any) error {
	res, err := s.db.Exec(statement, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return fmt.Errorf("exchange: a result already exists for %q", id)
	}
	return err
}

func (s *Store) Request(id string) (r CLIRequest, ok bool, err error) {
	err = s.db.QueryRow(`SELECT id,op,selector,chat_id,history,activate,force,file,message FROM requests WHERE id=? AND host=''`, id).Scan(&r.ID, &r.Op, &r.Selector, &r.ChatID, &r.History, &r.Activate, &r.Force, &r.File, &r.Message)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err == nil && r.Op == "send-file" {
		r.File = cliAttachmentAt(s.path, r.ID, r.File)
	}
	return r, err == nil, err
}

func (s *Store) IDs(after string) ([]string, error) { return s.ids("", after) }

func (s *Store) ids(host, after string) ([]string, error) {
	rows, err := s.db.Query(`SELECT id FROM requests WHERE host=? AND id>? ORDER BY id LIMIT ?`, host, after, batchSize)
	if err != nil {
		return nil, err
	}
	return scanIDs(rows)
}

func scanIDs(rows *sql.Rows) (ids []string, err error) {
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func exchangeResultInsert(tx *sql.Tx, id string, state HandoffState, r CLIResult, at int64) (err error) {
	if _, err = tx.Exec(`INSERT INTO results(id,error,completed_at,lines_present,handoff_state) VALUES(?,?,?,?,?)`, id, r.Error, at, r.Lines != nil, state); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO result_lines VALUES(?,?,?)`)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stmt.Close()) }()
	for i, line := range r.Lines {
		if _, err = stmt.Exec(id, i, line); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Complete(id string, r CLIResult, at time.Time) error {
	return s.complete(id, "", handoffPending, handoffCLI, r, at)
}

func (s *Store) complete(id, host string, from, to HandoffState, r CLIResult, at time.Time) (err error) {
	if len(r.Lines) > maxResultLines {
		return fmt.Errorf("exchange: result %q exceeds %d lines", id, maxResultLines)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer rollback(tx, &err)
	res, err := tx.Exec(`DELETE FROM requests WHERE id=? AND host=? AND handoff_state=?`, id, host, from)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	if err = exchangeResultInsert(tx, id, to, r, at.UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Result(id string) (CLIResult, bool, error) {
	r, ok, err := s.readResult(id, handoffCLI)
	if r.State != handoffCLI {
		return CLIResult{}, false, err
	}
	return r.CLIResult, ok, err
}

func (s *Store) readResult(id string, kind HandoffState) (r HostReceipt, ok bool, err error) {
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return r, false, err
	}
	defer rollback(tx, &err)
	var present bool
	columns := "error,lines_present,handoff_state"
	values := []any{&r.Error, &present, &r.State}
	withDisposition, err := s.readHostDisposition(tx, kind)
	if err != nil {
		return r, false, err
	}
	if withDisposition {
		columns += ",host_disposition"
		values = append(values, &r.Disposition)
	}
	err = tx.QueryRow(`SELECT `+columns+` FROM results WHERE id=?`, id).Scan(values...)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	if present {
		r.Lines = []string{}
	}
	rows, err := tx.Query(`SELECT text FROM result_lines WHERE request_id=? ORDER BY position LIMIT ?`, id, maxResultLines+1)
	if err != nil {
		return r, false, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var l string
		if err = rows.Scan(&l); err != nil {
			return r, false, err
		}
		if len(r.Lines) == maxResultLines {
			return r, false, fmt.Errorf("exchange: result %q exceeds %d lines", id, maxResultLines)
		}
		r.Lines = append(r.Lines, l)
	}
	err = rows.Err()
	return r, err == nil, err
}

func (s *Store) Ack(id string) error {
	_, err := s.db.Exec(`DELETE FROM results WHERE id=?`, id)
	return err
}
func (s *Store) Pending() (bool, error) {
	var yes bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM requests WHERE host='')`).Scan(&yes)
	return yes, err
}
func (s *Store) Expire(before time.Time) ([]string, error) {
	// A quiet watcher performs no write transaction or journal work.
	var any bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM results WHERE completed_at<?)`, before.UnixMilli()).Scan(&any); err != nil {
		return nil, err
	}
	if !any {
		return nil, nil
	}
	rows, err := s.db.Query(`DELETE FROM results WHERE id IN(SELECT id FROM results WHERE completed_at<? ORDER BY completed_at,id LIMIT ?) RETURNING id`, before.UnixMilli(), batchSize)
	if err != nil {
		return nil, err
	}
	return scanIDs(rows)
}

func (s *Store) Workflow() (r WorkflowRequest, rev string, ok bool, err error) {
	err = s.db.QueryRow(`SELECT revision,enabled,file FROM workflow WHERE id=1`).Scan(&rev, &r.Enabled, &r.WebhookURLFile)
	if errors.Is(err, sql.ErrNoRows) {
		return r, "", false, nil
	}
	return r, rev, err == nil, err
}
func (s *Store) SetWorkflow(rev string, r WorkflowRequest) error {
	_, err := s.db.Exec(`INSERT INTO workflow VALUES(1,?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,enabled=excluded.enabled,file=excluded.file`, rev, r.Enabled, r.WebhookURLFile)
	return err
}
func (s *Store) ClearWorkflow(rev string) error {
	_, err := s.db.Exec(`DELETE FROM workflow WHERE id=1 AND revision=?`, rev)
	return err
}

func (s *Store) readHostDisposition(tx *sql.Tx, kind HandoffState) (bool, error) {
	if kind == handoffCLI {
		return false, nil
	}
	if s.mode != readOnly {
		return true, nil
	}
	// Determine the version in the same snapshot as the result. A writer
	// can upgrade an rc.3 mailbox while this read-only connection stays open.
	var version int
	err := tx.QueryRow("PRAGMA user_version").Scan(&version)
	return version >= 3, err
}
