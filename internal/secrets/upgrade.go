package secrets

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
)

// ClaimLegacy reserves an rc.1–rc.3 key for the approved configuration before
// publication. An interrupted import can resume from the retained source.
func (s *Store) ClaimLegacy(ctx context.Context, name, configPath string) (_ string, err error) {
	if err := s.checkFile(); err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(s.path))
	if err != nil {
		return "", err
	}
	if dir != filepath.Dir(configPath) {
		return "", errors.New("legacy secret and approved configuration must share a directory")
	}
	db, err := sqlitestate.Open(s.path, false)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var key string
	if err := tx.QueryRowContext(ctx, selectSecret, name).Scan(&key); err != nil {
		return "", err
	}
	if err := Validate(name, key); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS pih_secret_claim(name TEXT PRIMARY KEY, config_file TEXT NOT NULL) STRICT"); err != nil {
		return "", err
	}
	config := filepath.Base(configPath)
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO pih_secret_claim VALUES(?,?)", name, config); err != nil {
		return "", err
	}
	var owner string
	if err := tx.QueryRowContext(ctx, "SELECT config_file FROM pih_secret_claim WHERE name=?", name).Scan(&owner); err != nil {
		return "", err
	}
	if owner != config {
		return "", errors.New("legacy secret was claimed by a different configuration")
	}
	return key, tx.Commit()
}
