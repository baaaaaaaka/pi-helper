package exchange

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

type HandoffState string

const (
	handoffCLI          HandoffState = ""
	handoffPending      HandoffState = "pending"
	handoffStarted      HandoffState = "started"
	HandoffAcknowledged HandoffState = "acknowledged"
	HandoffUnknown      HandoffState = "unknown"
)

type HostOperation string

const (
	HostInput     HostOperation = ""
	HostCancel    HostOperation = "cancel"
	HostSteer     HostOperation = "steer"
	HostSettings  HostOperation = "settings"
	MaxHostImages               = 32
)

const hostImagesDDL = `CREATE TABLE host_images(
 request_id TEXT NOT NULL REFERENCES requests(id) ON DELETE CASCADE,
 position INTEGER NOT NULL CHECK(position>=0 AND position<32), path TEXT NOT NULL,
 PRIMARY KEY(request_id,position));`

// HostRequest identifies the session by its path under the shared root and header ID.
type HostRequest struct {
	ID, Host, SessionPath, SessionID, Message string
	Operation                                 HostOperation
	TargetInput, Model, Effort, FilesDir      string
	Queue                                     bool
	Images                                    [MaxHostImages]string
}

// MessageAtFilesDir translates the shared root used by the sender.
func (r HostRequest) MessageAtFilesDir(dir string) string {
	if r.FilesDir == "" || dir == "" || r.FilesDir == dir {
		return r.Message
	}
	separator := string(filepath.Separator)
	return strings.ReplaceAll(r.Message, r.FilesDir+separator, dir+separator)
}

type HostDisposition string

const (
	HostDelivered    HostDisposition = "delivered"
	HostHandled      HostDisposition = "handled"
	HostFailed       HostDisposition = "failed"
	HostWrongTarget  HostDisposition = "wrong_target"
	HostSteerExpired HostDisposition = "steer_expired"
)

type HostReceipt struct {
	State       HandoffState
	Disposition HostDisposition
	CLIResult
}

func (s *Store) SubmitHost(r HostRequest) error {
	inserted, err := s.putHost(r)
	if err == nil && !inserted {
		return errors.New("exchange: host request already exists")
	}
	return err
}

func (s *Store) EnsureHost(r HostRequest) error {
	_, err := s.putHost(r)
	return err
}

func (s *Store) putHost(r HostRequest) (inserted bool, err error) {
	if r.Host == "" || r.SessionPath == "" || r.SessionID == "" {
		return false, errors.New("exchange: host, session path and session ID are required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer rollback(tx, &err)
	result, err := tx.Exec(`INSERT INTO requests(id,op,selector,chat_id,history,activate,force,file,message,host,session_path,session_id,files_dir)
 SELECT ?,?,?,?,0,0,?,?,?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM results WHERE id=?) ON CONFLICT(id) DO NOTHING`,
		r.ID, r.Operation, r.TargetInput, r.Effort, r.Queue, r.Model, r.Message, r.Host, r.SessionPath, r.SessionID, r.FilesDir, r.ID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	for i, path := range r.Images {
		if path != "" {
			if _, err := tx.Exec(`INSERT INTO host_images VALUES(?,?,?)`, r.ID, i, path); err != nil {
				return false, err
			}
		}
	}
	err = tx.Commit()
	return err == nil, err
}

func (s *Store) WithdrawHost(host, id string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM requests WHERE id=? AND host=? AND host<>'' AND handoff_state=?`, id, host, handoffPending)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n != 0, err
}

func (s *Store) IsHostCancel(host, id string) (bool, error) {
	var found bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM requests WHERE id=? AND host=? AND op=?)`,
		id, host, HostCancel).Scan(&found)
	return found, err
}

// HostIDs pages through requests for one host, including interrupted handoffs.
func (s *Store) HostIDs(host, after string) ([]string, error) {
	if host == "" {
		return nil, errors.New("exchange: host is required")
	}
	return s.ids(host, after)
}

// DeliverHost commits the claim before invoking the host. A callback error
// leaves the claim available for reconciliation.
func (s *Store) DeliverHost(ctx context.Context, host, id string, at time.Time, deliver func(context.Context, HostRequest) (CLIResult, error)) error {
	r, ok, err := s.claimHost(ctx, host, id)
	if err != nil || !ok {
		return err
	}
	receipt, err := deliver(ctx, r)
	if err != nil {
		return err
	}
	return s.complete(id, host, handoffStarted, HandoffAcknowledged, receipt, at)
}

func (s *Store) claimHost(ctx context.Context, host, id string) (r HostRequest, ok bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return r, false, err
	}
	defer rollback(tx, &err)
	r, ok, err = scanHostRequest(tx.QueryRowContext(ctx, `UPDATE requests SET handoff_state=?
 WHERE id=? AND host=? AND host<>'' AND handoff_state=?
 RETURNING `+hostFields, handoffStarted, id, host, handoffPending))
	if err != nil || !ok {
		return r, false, err
	}
	if err := readHostImages(ctx, tx, &r); err != nil {
		return r, false, err
	}
	err = tx.Commit()
	return r, err == nil, err
}

func readHostImages(ctx context.Context, tx *sql.Tx, r *HostRequest) (err error) {
	rows, err := tx.QueryContext(ctx, `SELECT position,path FROM host_images WHERE request_id=? LIMIT ?`, r.ID, MaxHostImages)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var pos int
		var path string
		if err := rows.Scan(&pos, &path); err != nil {
			return err
		}
		if pos < 0 || pos >= len(r.Images) {
			return errors.New("exchange: invalid image position")
		}
		r.Images[pos] = path
	}
	return rows.Err()
}

// RecoverHost requires that the previous delivery attempt has stopped. Lookup
// checks receipts or pih.input evidence by request ID, without invoking the host.
func (s *Store) RecoverHost(ctx context.Context, host, id string, at time.Time, lookup func(context.Context, HostRequest) (CLIResult, bool, error)) error {
	r, ok, err := scanHostRequest(s.db.QueryRowContext(ctx, `SELECT `+hostFields+`
 FROM requests WHERE id=? AND host=? AND host<>'' AND handoff_state=?`, id, host, handoffStarted))
	if err != nil || !ok {
		return err
	}
	receipt, found, err := lookup(ctx, r)
	if err != nil {
		return err
	}
	if !found {
		return s.complete(id, host, handoffStarted, HandoffUnknown, CLIResult{}, at)
	}
	return s.complete(id, host, handoffStarted, HandoffAcknowledged, receipt, at)
}

const hostFields = "id,host,session_path,session_id,message,op,selector,file,chat_id,force,files_dir"

func scanHostRequest(row *sql.Row) (r HostRequest, ok bool, err error) {
	err = row.Scan(&r.ID, &r.Host, &r.SessionPath, &r.SessionID, &r.Message, &r.Operation, &r.TargetInput, &r.Model, &r.Effort, &r.Queue, &r.FilesDir)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

func (s *Store) HostResult(id string) (HostReceipt, bool, error) {
	r, ok, err := s.readResult(id, HandoffAcknowledged)
	if r.State == handoffCLI {
		return HostReceipt{}, false, err
	}
	return r, ok, err
}

// RecordHostDisposition records the first matching event after admission.
func (s *Store) RecordHostDisposition(id string, status HostDisposition) error {
	_, err := s.db.Exec(`UPDATE results SET host_disposition=? WHERE id=? AND handoff_state='acknowledged' AND host_disposition=''`, status, id)
	return err
}

// HostPending returns the destination of a request still present in the mailbox.
func (s *Store) HostPending(id string) (string, error) {
	var host string
	err := s.db.QueryRow(`SELECT host FROM requests WHERE id=? AND host<>''`, id).Scan(&host)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return host, err
}
