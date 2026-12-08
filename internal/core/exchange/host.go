package exchange

import (
	"context"
	"database/sql"
	"errors"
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

// HostRequest routes one input to a session identified by canonical path and header ID.
type HostRequest struct {
	ID, Host, SessionPath, SessionID, Message string
}

type HostReceipt struct {
	State HandoffState
	CLIResult
}

func (s *Store) SubmitHost(r HostRequest) error {
	if r.Host == "" || r.SessionPath == "" || r.SessionID == "" {
		return errors.New("exchange: host, session path and session ID are required")
	}
	return s.submit(r.ID, `INSERT INTO requests(id,op,selector,chat_id,history,activate,force,file,message,host,session_path,session_id)
 SELECT ?,'','','',0,0,0,'',?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM results WHERE id=?)`,
		r.ID, r.Message, r.Host, r.SessionPath, r.SessionID, r.ID)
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
 RETURNING id,host,session_path,session_id,message`, handoffStarted, id, host, handoffPending))
	if err != nil || !ok {
		return r, false, err
	}
	err = tx.Commit()
	return r, err == nil, err
}

// RecoverHost requires that the previous delivery attempt has stopped. Lookup
// checks receipts or pih.input evidence by request ID, without invoking the host.
func (s *Store) RecoverHost(ctx context.Context, host, id string, at time.Time, lookup func(context.Context, HostRequest) (CLIResult, bool, error)) error {
	r, ok, err := scanHostRequest(s.db.QueryRowContext(ctx, `SELECT id,host,session_path,session_id,message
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

func scanHostRequest(row *sql.Row) (r HostRequest, ok bool, err error) {
	err = row.Scan(&r.ID, &r.Host, &r.SessionPath, &r.SessionID, &r.Message)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

func (s *Store) HostResult(id string) (HostReceipt, bool, error) {
	r, ok, err := s.readResult(id)
	if r.State == handoffCLI {
		return HostReceipt{}, false, err
	}
	return r, ok, err
}
