package exchange

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/sqlitepub"
	_ "modernc.org/sqlite"
)

// Store uses SQLite's rollback journal so independent hosts do not share a WAL index.
type Store struct {
	db   *sql.DB
	path string
	mode fileMode
}

const (
	exchangeName  = "exchange.sqlite"
	schemaVersion = 3
	busyTimeoutMS = 5000
)

type fileMode string

const (
	readOnly  fileMode = "ro"
	readWrite fileMode = "rw"
)

func Path(anchor string) string {
	return filepath.Join(filepath.Dir(anchor), exchangeName)
}

func Open(anchor string) (*Store, error)         { return open(Path(anchor), readWrite) }
func OpenReadOnly(anchor string) (*Store, error) { return open(Path(anchor), readOnly) }
func (s *Store) Close() error                    { return s.db.Close() }

func open(path string, mode fileMode) (*Store, error) {
	if err := prepareFile(path, mode); err != nil {
		return nil, err
	}
	uri, err := sqliteURI(path, mode)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err = checkJournal(db); err == nil {
		err = openSchema(db, path, mode)
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &Store{db: db, path: path, mode: mode}, nil
}

func prepareFile(path string, mode fileMode) error {
	info, err := sqlitepub.Inspect(path)
	if mode == readWrite && errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err := createFile(path); err != nil {
			return err
		}
		info, err = sqlitepub.Inspect(path)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("exchange: state is not a regular file: %s", path)
	}
	if mode == readWrite && runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		return os.Chmod(path, 0600)
	}
	return nil
}

func createFile(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

func sqliteURI(path string, mode fileMode) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(abs)
	u := url.URL{Scheme: "file", Path: slash}
	if len(slash) >= 2 && slash[1] == ':' {
		u.Path = "/" + slash
	}
	if strings.HasPrefix(slash, "//") {
		u.Host, u.Path, _ = strings.Cut(strings.TrimPrefix(slash, "//"), "/")
		u.Path = "/" + u.Path
	}
	q := url.Values{
		"_txlock": {"immediate"},
		"_pragma": {fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS), "foreign_keys(1)", "synchronous(FULL)"},
		"mode":    {string(mode)},
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func checkJournal(db *sql.DB) error {
	var journal string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&journal); err != nil {
		return err
	}
	if journal != "delete" {
		return fmt.Errorf("exchange: unsupported journal mode %q", journal)
	}
	return nil
}

func openSchema(db *sql.DB, path string, mode fileMode) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if mode == readOnly {
		if v == 1 || v == 2 {
			return nil // Readers only use the original CLI and receipt tables.
		}
		return checkVersion(v)
	}
	if v == 0 {
		sealed, err := sqlitepub.Exists(path)
		if err != nil {
			return err
		}
		if sealed {
			if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
				return err
			}
			if v == 0 {
				return checkVersion(v)
			}
		}
	}
	if v < schemaVersion {
		if err := initSchema(db); err != nil {
			return err
		}
	} else if err := checkVersion(v); err != nil {
		return err
	}
	return sqlitepub.Seal(path)
}

func initSchema(db *sql.DB) (err error) {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer rollback(tx, &err)
	var v int
	if err = tx.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	switch v {
	case 0:
		if _, err = tx.Exec(exchangeDDL); err != nil {
			return err
		}
	case 1, 2:
	default:
		return checkVersion(v)
	}
	if v < 2 {
		if _, err = tx.Exec(hostImagesDDL); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`ALTER TABLE requests ADD COLUMN files_dir TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if _, err = tx.Exec(`ALTER TABLE results ADD COLUMN host_disposition TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if _, err = tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func checkVersion(v int) error {
	if v != schemaVersion {
		return fmt.Errorf("unsupported CLI exchange schema %d", v)
	}
	return nil
}

func rollback(tx *sql.Tx, err *error) {
	if cause := tx.Rollback(); cause != nil && !errors.Is(cause, sql.ErrTxDone) {
		*err = errors.Join(*err, cause)
	}
}
