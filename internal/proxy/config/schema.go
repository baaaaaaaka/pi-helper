package config

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
)

func initializeConfigDatabase(db *sql.DB) error {
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	switch version {
	case 1:
		return sqlitestate.CommitSchema(tx, db)
	case 0:
	default:
		return fmt.Errorf("unsupported config database version %d", version)
	}
	for _, q := range configSchema() {
		if _, err = tx.Exec(q); err != nil {
			return err
		}
	}
	cfg := Config{Version: CurrentVersion, MinReader: MinReaderVersion}
	if _, err = tx.Exec(headerPut, headerArgs(cfg)...); err != nil {
		return err
	}
	if _, err = tx.Exec(`PRAGMA user_version=1`); err != nil {
		return err
	}
	return sqlitestate.CommitSchema(tx, db)
}
