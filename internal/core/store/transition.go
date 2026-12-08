package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// Table and update expressions come from the typed methods in this package.
func move[S ~string](t *Tx, table string, id int64, to S, exits func(S) []S, set string, args ...any) error {
	if t.readOnly {
		return ErrReadOnly
	}
	var from S
	err := t.row("SELECT state FROM "+table+" WHERE id=?", id).Scan(&from)
	if errors.Is(err, sql.ErrNoRows) {
		return missing(table, id)
	}
	if err != nil {
		return err
	}
	if !slices.Contains(exits(from), to) {
		return fmt.Errorf("%w: %s %d: %s to %s", ErrState, table, id, from, to)
	}
	_, err = t.exec("UPDATE "+table+" SET "+set+" WHERE id=?", append(args, id)...)
	return err
}
