// Package sqlitestate opens the proxy configuration and instance state
// database.
package sqlitestate

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	_ "modernc.org/sqlite"
)

// Open returns one reusable connection. Rollback journals support independent
// processes without WAL shared memory; shared filesystems must still provide
// working SQLite file locks. Callers own schema checks and business transactions.
func Open(path string, readonly bool) (*sql.DB, error) {
	mode := "rwc"
	if readonly {
		mode = "ro"
	}
	return open(path, mode, "5000")
}

// OpenReadOnlyNow returns immediately on SQLite lock contention.
func OpenReadOnlyNow(path string) (*sql.DB, error) {
	return open(path, "ro", "0")
}

func open(path, mode, busyMillis string) (*sql.DB, error) {
	if err := prepareFile(path, mode); err != nil {
		return nil, err
	}
	uri, err := sqliteURI(path, mode, busyMillis)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	var journal string
	if err = db.QueryRow(`PRAGMA journal_mode`).Scan(&journal); err == nil && journal != "delete" {
		err = fmt.Errorf("unsupported peripheral state journal mode %q: %s", journal, path)
	}
	if err == nil {
		err = CheckPublishedSchema(db)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func prepareFile(path, mode string) error {
	readonly := mode == "ro"
	if _, err := Inspect(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	if mode == "rwc" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			err = f.Close()
		}
		if err != nil && !os.IsExist(err) {
			return err
		}
	}
	info, err := Inspect(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("SQLite state is not a regular file: %s", path)
	}
	// Windows Chmod controls the read-only bit, not the file's DACL. Repeating
	// it cannot establish Unix permissions and would dirty metadata on open.
	if !readonly && runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		if err = os.Chmod(path, 0600); err != nil {
			return err
		}
	}
	return nil
}

func sqliteURI(path, mode, busyMillis string) (string, error) {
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
	q := url.Values{"_txlock": {"immediate"}, "_pragma": {"busy_timeout(" + busyMillis + ")", "foreign_keys(1)", "synchronous(FULL)"}}
	q.Set("mode", mode)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
