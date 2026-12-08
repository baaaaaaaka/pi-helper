package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	sqlite "modernc.org/sqlite"
)

const (
	busyTimeoutMS   = 5000
	readConnections = 4
)

type fileMode string

const (
	fileRead      fileMode = "ro"
	fileQueryOnly fileMode = "query-only"
	fileExisting  fileMode = "rw"
	fileCreate    fileMode = "rwc"
)

func pragmas(path string) []string {
	syncMode := "synchronous(NORMAL)"
	if networkFS(filepath.Dir(path)) {
		syncMode = "synchronous(FULL)"
	}
	return []string{"foreign_keys(ON)", syncMode, "temp_store(MEMORY)", "cache_size(-16000)", "journal_size_limit(67108864)"}
}

func fileDSN(path string, q url.Values) string {
	uri := url.URL{Path: filepath.ToSlash(path)}
	return "file:" + uri.EscapedPath() + "?" + q.Encode()
}

func baseDSN(mode fileMode) url.Values {
	q := url.Values{}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS))
	q.Set("mode", string(mode))
	if mode == fileQueryOnly {
		q.Set("mode", string(fileExisting))
	}
	if mode == fileExisting || mode == fileCreate {
		q.Set("_txlock", "immediate")
	}
	return q
}

func dsn(path string, mode fileMode) string {
	q := baseDSN(mode)
	for _, p := range pragmas(path) {
		q.Add("_pragma", p)
	}
	return fileDSN(path, q)
}

func openExclusive(path string, mode fileMode) *sql.DB {
	q := baseDSN(mode)
	q.Add("_pragma", "locking_mode(EXCLUSIVE)")
	after := pragmas(path)
	if mode == fileQueryOnly {
		after = append(after, "query_only(ON)")
	}
	return sql.OpenDB(exclusiveConnector{dsn: fileDSN(path, q), after: after})
}

// Exclusive locking must precede any read pragma so the WAL index stays off
// the shared filesystem.
type exclusiveConnector struct {
	dsn   string
	after []string
}

func (c exclusiveConnector) Driver() driver.Driver { return &sqlite.Driver{} }

func (c exclusiveConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.dsn)
	if err != nil {
		return nil, err
	}
	ex, ok := conn.(driver.ExecerContext)
	if !ok {
		return nil, errors.Join(errors.New("store: SQLite driver cannot execute pragmas"), conn.Close())
	}
	for _, p := range c.after {
		if _, err := ex.ExecContext(ctx, "PRAGMA "+p, nil); err != nil {
			return nil, errors.Join(err, conn.Close())
		}
	}
	return conn, nil
}

func (s *Store) open(opt Options) error {
	_, err := os.Stat(s.path)
	fresh := errors.Is(err, os.ErrNotExist)
	if err != nil && (!fresh || opt.ReadOnly || opt.RequireExisting) {
		return err
	}

	access := pooled
	if opt.Exclusive || networkFS(filepath.Dir(s.path)) {
		access = exclusive
	}
	if opt.ReadOnly {
		if access == exclusive {
			s.r = openExclusive(s.path, fileQueryOnly)
			s.r.SetMaxOpenConns(1)
		} else if err := s.openReadPool(); err != nil {
			return err
		}
		return checkReadVersion(s.r)
	}
	mode := fileCreate
	if opt.RequireExisting {
		mode = fileExisting
	}
	return s.openWriter(mode, access)
}

type connectionMode int

const (
	pooled connectionMode = iota
	exclusive
)

func (s *Store) openWriter(mode fileMode, access connectionMode) error {
	if access == exclusive {
		s.w = openExclusive(s.path, mode)
	} else {
		var err error
		s.w, err = sql.Open("sqlite", dsn(s.path, mode))
		if err != nil {
			return err
		}
	}
	s.w.SetMaxOpenConns(1)
	s.w.SetMaxIdleConns(1)
	if err := s.prepare(mode); err != nil {
		return err
	}
	if access == exclusive {
		s.r = s.w
		return nil
	}
	return s.openPool(dsn(s.path, fileRead))
}

func (s *Store) openPool(source string) error {
	var err error
	s.r, err = sql.Open("sqlite", source)
	if err != nil {
		return err
	}
	s.r.SetMaxOpenConns(readConnections)
	return s.r.Ping()
}

func (s *Store) openReadPool() error {
	source := dsn(s.path, fileRead)
	_, err := os.Stat(s.path + "-wal")
	if errors.Is(err, os.ErrNotExist) {
		// SQLite otherwise creates WAL sidecars when reading a quiescent store.
		source += "&immutable=1"
	} else if err != nil {
		return err
	}
	return s.openPool(source)
}

func checkReadVersion(db *sql.DB) error {
	version, err := readVersion(db)
	if err != nil {
		return err
	}
	if version != SchemaVersion {
		return fmt.Errorf("%w: read-only schema %d", ErrUnknownVersion, version)
	}
	return nil
}

type versionQuerier interface{ QueryRow(string, ...any) *sql.Row }

func readVersion(q versionQuerier) (int, error) {
	var app, ver int
	if err := q.QueryRow("PRAGMA application_id").Scan(&app); err != nil {
		return 0, err
	}
	if err := q.QueryRow("PRAGMA user_version").Scan(&ver); err != nil {
		return 0, err
	}
	if app == 0 && ver == 0 {
		var hasSchema bool
		if err := q.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&hasSchema); err != nil {
			return 0, err
		}
		if !hasSchema {
			return 0, nil
		}
	}
	if app != ApplicationID || ver < 1 || ver > SchemaVersion {
		return 0, fmt.Errorf("%w: application_id %#x, user_version %d", ErrUnknownVersion, app, ver)
	}
	return ver, nil
}

func (s *Store) prepare(mode fileMode) error {
	ver, err := readVersion(s.w)
	if err != nil {
		return err
	}
	if ver == 0 {
		if mode == fileExisting {
			return fmt.Errorf("%w: missing published schema", ErrUnknownVersion)
		}
		if _, err := s.w.Exec("PRAGMA page_size=4096; PRAGMA auto_vacuum=INCREMENTAL"); err != nil {
			return err
		}
	}
	var journal string
	if err := s.w.QueryRow("PRAGMA journal_mode=WAL").Scan(&journal); err != nil {
		return err
	}
	if !strings.EqualFold(journal, "wal") {
		return fmt.Errorf("store: journal mode %q, want WAL", journal)
	}
	if ver == SchemaVersion {
		return nil
	}
	return s.migrate()
}

func (s *Store) migrate() error {
	if s.ls != nil {
		if err := s.ls.Check(); err != nil {
			return err
		}
	}
	return s.write(func(t *Tx) error {
		ver, err := readVersion(t.tx)
		if err != nil {
			return err
		}
		for ; ver < SchemaVersion; ver++ {
			if err := t.applyMigration(ver); err != nil {
				return fmt.Errorf("store: migration %d: %w", ver+1, err)
			}
		}
		return nil
	})
}

func (t *Tx) applyMigration(ver int) error {
	if _, err := t.exec(migrations()[ver]); err != nil {
		return err
	}
	if ver == 0 {
		if _, err := t.exec(fmt.Sprintf("PRAGMA application_id=%d", ApplicationID)); err != nil {
			return err
		}
		if err := t.SetMeta("created_at", fmt.Sprint(t.now)); err != nil {
			return err
		}
	}
	_, err := t.exec(fmt.Sprintf("PRAGMA user_version=%d", ver+1))
	return err
}
