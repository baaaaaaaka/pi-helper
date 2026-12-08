package sqlitestate

import (
	"database/sql"
	"fmt"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/sqlitepub"
)

const publicationMagic = sqlitepub.Magic

// Inspect distinguishes a new location from the loss of published state.
func Inspect(path string) (os.FileInfo, error) { return sqlitepub.Inspect(path) }

// CommitSchema seals a newly initialized database.
// It is used only at schema admission, never for ordinary business mutations.
func CommitSchema(tx *sql.Tx, db *sql.DB) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	return Seal(db)
}

// CheckPublishedSchema also serves owners that retain a separate WAL opener.
// A published database cannot re-enter the schema initialization branch.
func CheckPublishedSchema(db *sql.DB) error {
	var seq int
	var name, path string
	if err := db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
		return err
	}
	sealed, err := sqlitepub.Exists(path)
	if err != nil || !sealed {
		return err
	}
	var version int
	if err = db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		return fmt.Errorf("published SQLite database has no schema: %s", path)
	}
	return nil
}

// Seal runs after schema and data commit. Existing
// markers cause no writes. Portable immutable install manifests are published
// with their owning directory and do not use this separate mutable-store seal.
func Seal(db *sql.DB) error {
	var seq int
	var name, path string
	if err := db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
		return err
	}
	if name != "main" || path == "" {
		return fmt.Errorf("SQLite publication requires a file database")
	}
	sealed, err := sqlitepub.Exists(path)
	if err != nil {
		return err
	}
	if sealed {
		return nil
	}
	var version int
	if err = db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		return fmt.Errorf("cannot publish uncommitted SQLite schema: %s", path)
	}
	return sqlitepub.Seal(path)
}
