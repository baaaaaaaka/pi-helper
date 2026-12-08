package sqlitestate

import (
	"context"
	"database/sql"
	"fmt"
)

// InitSchema takes the writer before inspecting the version so concurrent
// openers cannot both plan the initial schema.
func InitSchema(ctx context.Context, db *sql.DB, version int, schema ...string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current int
	if err = tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&current); err != nil {
		return err
	}
	switch current {
	case version:
	case 0:
		if err := createSchema(ctx, tx, version, schema); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported SQLite schema version %d (expected %d)", current, version)
	}
	return CommitSchema(tx, db)
}

func createSchema(ctx context.Context, tx *sql.Tx, version int, schema []string) error {
	var hasObjects bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema)`).Scan(&hasObjects); err != nil {
		return err
	}
	if hasObjects {
		return fmt.Errorf("unversioned SQLite database already has a schema")
	}
	for _, stmt := range schema {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", version))
	return err
}
