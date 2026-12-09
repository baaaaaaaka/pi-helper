package self

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	BootFile          = "boot.sqlite"
	maxBootRecordSize = 64 << 10
	bootProtocol      = 1
)

var ErrCorruptBoot = errors.New("invalid SQLite boot record")

type TrialPhase uint8

const (
	TrialNone TrialPhase = iota
	TrialPending
	TrialAttempted
)

type State struct {
	Generation int64
	Good       string
	Previous   string
	Candidate  string
	Digest     string
	Trial      TrialPhase
}

func (s State) activate(version string) State {
	if s.Good != version {
		s.Previous, s.Good = s.Good, version
	}
	s.Candidate, s.Digest, s.Trial = "", "", TrialNone
	s.Generation++
	return s
}

func (s State) validate() error {
	valid := func(v string) bool { normalized, ok := NormalizeVersion(v); return ok && v == normalized }
	if s.Generation <= 0 || !valid(s.Good) || (s.Previous != "" && !valid(s.Previous)) {
		return errors.New("invalid pih boot record")
	}
	if s.Trial == TrialNone && s.Candidate == "" && s.Digest == "" {
		return nil
	}
	digest, err := hex.DecodeString(s.Digest)
	if !s.validTrialPhase() || err != nil || len(digest) != 32 || !valid(s.Candidate) || compareVersion(s.Candidate, s.Good) <= 0 {
		return errors.New("invalid pih boot candidate")
	}
	return nil
}

func (s State) validTrialPhase() bool {
	return s.Trial == TrialPending || s.Trial == TrialAttempted
}

func (s Store) Snapshot(ctx context.Context) (state State, err error) {
	if !filepath.IsAbs(s.Root) {
		return state, errors.New("pih runtime root must be absolute")
	}
	db, err := readSnapshot(ctx, filepath.Join(s.Root, BootFile))
	if err != nil {
		return state, classifyBootError(err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var protocol int
	err = db.QueryRowContext(ctx, "SELECT protocol,generation,good,previous,candidate,digest,trial FROM boot WHERE id=1").
		Scan(&protocol, &state.Generation, &state.Good, &state.Previous, &state.Candidate, &state.Digest, &state.Trial)
	if err != nil {
		return state, classifyBootError(err)
	}
	if protocol != bootProtocol {
		return state, fmt.Errorf("unsupported pih boot protocol %d", protocol)
	}
	if err := state.validate(); err != nil {
		return state, errors.Join(ErrCorruptBoot, err)
	}
	return state, nil
}

func classifyBootError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errors.Join(ErrCorruptBoot, err)
	}
	var failure *sqlite.Error
	if errors.As(err, &failure) {
		switch failure.Code() & 0xff {
		case sqlite3.SQLITE_CORRUPT, sqlite3.SQLITE_NOTADB:
			return errors.Join(ErrCorruptBoot, err)
		}
	}
	return err
}

func readSnapshot(ctx context.Context, path string) (*sql.DB, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBootRecordSize {
		return nil, fmt.Errorf("invalid SQLite boot record %s", path)
	}
	f, err := openVersionPointerFile(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBootRecordSize+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if len(data) < 16 || len(data) > maxBootRecordSize || string(data[:16]) != "SQLite format 3\x00" {
		return nil, fmt.Errorf("%w %s", ErrCorruptBoot, path)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := decodeSnapshot(ctx, db, data); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func decodeSnapshot(ctx context.Context, db *sql.DB, data []byte) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	return conn.Raw(func(raw any) error {
		decoder, ok := raw.(interface{ Deserialize([]byte) error })
		if !ok {
			return errors.New("SQLite driver cannot open pih boot snapshots")
		}
		return decoder.Deserialize(data)
	})
}

func (s Store) writeState(ctx context.Context, state State) (err error) {
	if err := state.validate(); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Root, ".pih-boot-*")
	if err != nil {
		return err
	}
	defer func() {
		if removeErr := os.Remove(f.Name()); !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	if err := f.Close(); err != nil {
		return err
	}
	if err := encodeSnapshot(ctx, f.Name(), state); err != nil {
		return err
	}
	if err := replaceActiveFile(f.Name(), filepath.Join(s.Root, BootFile)); err != nil {
		return err
	}
	return syncDir(s.Root)
}

func encodeSnapshot(ctx context.Context, path string, state State) (err error) {
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	if len(uri.Path) >= 2 && uri.Path[1] == ':' {
		uri.Path = "/" + uri.Path
	}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "CREATE TABLE boot(id INTEGER PRIMARY KEY CHECK(id=1),protocol INTEGER NOT NULL,generation INTEGER NOT NULL,good TEXT NOT NULL,previous TEXT NOT NULL,candidate TEXT NOT NULL,digest TEXT NOT NULL,trial INTEGER NOT NULL)"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO boot VALUES(1,?,?,?,?,?,?,?)", bootProtocol, state.Generation, state.Good, state.Previous, state.Candidate, state.Digest, state.Trial); err != nil {
		return err
	}
	return tx.Commit()
}
