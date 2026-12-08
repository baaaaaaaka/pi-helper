// Package store owns the typed SQLite state for one Teams domain.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

var (
	ErrFenced         = errors.New("store: fenced by a newer owner generation")
	ErrNotAcquired    = errors.New("store: owner not acquired")
	ErrOwnerLive      = errors.New("store: another live owner holds the store")
	ErrWrongHost      = errors.New("store: service is pinned to another host")
	ErrDisabled       = errors.New("store: disabled")
	ErrReadOnly       = errors.New("store: read-only transaction")
	ErrUnknownVersion = errors.New("store: unknown schema version")
	ErrNotFound       = errors.New("store: not found")
	ErrState          = errors.New("store: illegal state transition")
	ErrLimit          = errors.New("store: batch limit exceeded")
)

// Lease gates access to a database published by the external owner lease.
type Lease interface {
	Check() error
	Verify() error
}

type Options struct {
	Now             func() time.Time
	PIDAlive        func(int) bool
	Entropy         io.Reader
	Lease           Lease
	ReadOnly        bool
	RequireExisting bool
	Exclusive       bool
}

type Store struct {
	path    string
	w, r    *sql.DB
	now     func() time.Time
	pid     func(int) bool
	ls      Lease
	seed    [32]byte
	ownerMu sync.Mutex
	gen     int64
	changed chan struct{}
}

const (
	maxPage  = 128
	maxBatch = 256
)

func Open(path string) (*Store, error) { return OpenWith(path, Options{}) }

func OpenWith(path string, opt Options) (*Store, error) {
	s := &Store{path: path, now: opt.Now, pid: opt.PIDAlive, ls: opt.Lease, changed: make(chan struct{}, 1)}
	if s.now == nil {
		s.now = time.Now
	}
	if s.pid == nil {
		s.pid = pidAlive
	}
	if opt.Lease != nil {
		if err := opt.Lease.Check(); err != nil {
			return nil, err
		}
	}
	if !opt.ReadOnly {
		if opt.Entropy == nil {
			opt.Entropy = rand.Reader
		}
		if _, err := io.ReadFull(opt.Entropy, s.seed[:]); err != nil {
			return nil, err
		}
	}
	if err := s.open(opt); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

func (s *Store) Path() string { return s.path }

func (s *Store) Close() error {
	var err error
	if s.r != nil && s.r != s.w {
		err = s.r.Close()
	}
	if s.w != nil {
		err = errors.Join(err, s.w.Close())
	}
	return err
}

func (s *Store) Generation() int64 {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	return s.gen
}

// Changes coalesces transaction notifications for one subscriber.
func (s *Store) Changes() <-chan struct{} { return s.changed }

// Tx is valid only in its callback. Callbacks use the transaction's methods;
// they cannot call Store methods or perform external I/O.
type Tx struct {
	tx       *sql.Tx
	now      int64
	readOnly bool
	seed     [32]byte
}

func (t *Tx) Now() int64 { return t.now }

func (s *Store) Read(fn func(*Tx) error) (err error) {
	now := s.now().UnixMilli()
	tx, err := s.r.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer rollback(tx, &err)
	return fn(&Tx{tx: tx, now: now, readOnly: true})
}

func (s *Store) Update(fn func(*Tx) error) error {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if s.w == nil {
		return ErrReadOnly
	}
	if s.gen == 0 {
		return ErrNotAcquired
	}
	if err := s.checkLease(); err != nil {
		return err
	}
	return s.write(func(t *Tx) error {
		if err := t.checkGeneration(s.gen); err != nil {
			return err
		}
		return fn(t)
	})
}

func (s *Store) write(fn func(*Tx) error) (err error) {
	now := s.now().UnixMilli()
	tx, err := s.w.BeginTx(context.Background(), nil) // _txlock=immediate
	if err != nil {
		return err
	}
	defer rollback(tx, &err)
	t := &Tx{tx: tx, now: now, seed: s.seed}
	var before, after int64
	if err := t.row(`SELECT total_changes()`).Scan(&before); err != nil {
		return err
	}
	if err := fn(t); err != nil {
		return err
	}
	if err := t.row(`SELECT total_changes()`).Scan(&after); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if before != after {
		select {
		case s.changed <- struct{}{}:
		default:
		}
	}
	return nil
}

func rollback(tx *sql.Tx, err *error) {
	if cause := tx.Rollback(); cause != nil && !errors.Is(cause, sql.ErrTxDone) {
		*err = errors.Join(*err, cause)
	}
}

func (t *Tx) exec(q string, args ...any) (sql.Result, error) {
	if t.readOnly {
		return nil, ErrReadOnly
	}
	return t.tx.ExecContext(context.Background(), q, args...)
}

func (t *Tx) row(q string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(context.Background(), q, args...)
}

func (t *Tx) rows(q string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(context.Background(), q, args...)
}

func (t *Tx) insert(q string, args ...any) (int64, error) {
	if t.readOnly {
		return 0, ErrReadOnly
	}
	var id int64
	err := t.row(q, args...).Scan(&id)
	return id, err
}

func affected(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

type scanner interface{ Scan(...any) error }

func one[T any](row *sql.Row, scan func(scanner) (T, error)) (T, bool, error) {
	v, err := scan(row)
	if errors.Is(err, sql.ErrNoRows) {
		return v, false, nil
	}
	return v, err == nil, err
}

func list[T any](scan func(scanner) (T, error), rows *sql.Rows, err error) (out []T, result error) {
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, rows.Close()) }()
	for rows.Next() {
		if len(out) == maxBatch {
			return nil, ErrLimit
		}
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func value[T any](sc scanner) (T, error) {
	var v T
	err := sc.Scan(&v)
	return v, err
}

func missing(entity string, id int64) error {
	return fmt.Errorf("%w: %s %d", ErrNotFound, entity, id)
}
