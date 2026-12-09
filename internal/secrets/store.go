// Package secrets stores provider credentials in a private SQLite file.
package secrets

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
)

const maxKeyBytes = 64 << 10

// ValidName also makes the argument safe in Pi's shell command configuration.
func ValidName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	if !alnum(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !alnum(name[i]) && !strings.ContainsRune("_.-", rune(name[i])) {
			return false
		}
	}
	return true
}

func alnum(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' }

func Validate(name, key string) error {
	if !ValidName(name) || key == "" || len(key) > maxKeyBytes || key != strings.TrimSpace(key) || strings.ContainsAny(key, "\r\n\x00") {
		return errors.New("invalid secret name or value")
	}
	return nil
}

// Store uses SQLite's immediate transaction for cross-process serialization.
type Store struct{ path string }

func New(path string) *Store { return &Store{path: path} }

// ForConfig isolates names even when two configurations use the same base store.
func (s *Store) ForConfig(configPath string) *Store {
	return New(fmt.Sprintf("%s.%x", s.path, sha256.Sum256([]byte(configPath))))
}

func (s *Store) Put(ctx context.Context, name, key string) error {
	if err := Validate(name, key); err != nil {
		return err
	}
	db, err := sqlitestate.Open(s.path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS secrets(name TEXT PRIMARY KEY,value TEXT NOT NULL) STRICT`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO secrets(name,value) VALUES(?,?)
 ON CONFLICT(name) DO UPDATE SET value=excluded.value WHERE value<>excluded.value`, name, key); err != nil {
		return err
	}
	return tx.Commit()
}

type Authorize func(context.Context, string) error

func (s *Store) Get(ctx context.Context, name string, authorize Authorize) (string, error) {
	if !ValidName(name) || authorize == nil {
		return "", errors.New("secret requires a valid name and authorization")
	}
	if err := authorize(ctx, name); err != nil {
		return "", err
	}
	info, err := os.Lstat(s.path)
	if err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		return "", errors.New("secret database must have mode 0600")
	}
	db, err := sqlitestate.Open(s.path, true)
	if err != nil {
		return "", err
	}
	defer db.Close()
	var key string
	if err := db.QueryRowContext(ctx, `SELECT value FROM secrets WHERE name=?`, name).Scan(&key); err != nil {
		return "", fmt.Errorf("read secret %q: %w", name, err)
	}
	return key, nil
}
