// Package sqlitestate opens pih's small configuration and peripheral state
// databases. Core and delegation databases retain their own lease/WAL policy.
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

// Open uses a rollback journal so the registry cache can use shared storage.
func Open(path string) (*sql.DB, error) {
	info, err := CreateFile(path)
	if err != nil {
		return nil, err
	}
	// Windows Chmod controls the read-only bit, not the file's DACL. Repeating
	// it cannot establish Unix permissions and would dirty metadata on open.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		if err = os.Chmod(path, 0600); err != nil {
			return nil, err
		}
	}
	uri, err := fileURI(path)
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

// CreateFile prepares an owner-only file and rejects lost published state.
func CreateFile(path string) (os.FileInfo, error) {
	if _, err := Inspect(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = f.Close()
	}
	if err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := Inspect(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("SQLite state is not a regular file: %s", path)
	}
	return info, nil
}

func fileURI(path string) (string, error) {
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
	q := url.Values{"_txlock": {"immediate"}, "_pragma": {"busy_timeout(5000)", "foreign_keys(1)", "synchronous(FULL)"}}
	q.Set("mode", "rw")
	u.RawQuery = q.Encode()
	return u.String(), nil
}
