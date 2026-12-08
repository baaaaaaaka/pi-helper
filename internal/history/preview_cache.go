package history

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

func (c *Catalog) Preview(ctx context.Context, id session.SessionID, maxMessages int) (string, error) {
	if err := VerifyIdentity(ctx, id); err != nil {
		return "", err
	}
	st, err := os.Stat(id.Path)
	if err != nil {
		return "", err
	}
	body, err := c.cachedPreview(ctx, id, maxMessages, st)
	if err == nil {
		return body, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		c.report(err)
	}
	body, err = readPreview(ctx, id, maxMessages, 0)
	if err != nil {
		return "", err
	}
	after, err := os.Stat(id.Path)
	if err != nil {
		return "", err
	}
	if !os.SameFile(st, after) || st.Size() != after.Size() || !st.ModTime().Equal(after.ModTime()) {
		return body, nil
	}
	if len(body) < min(int(c.config.Budget)/4, PreviewMaxBytes) {
		err := c.storePreview(ctx, id, maxMessages, st, body)
		if err != nil && !errors.Is(err, errWriterBusy) {
			c.report(err)
		}
	}
	return body, nil
}

func (c *Catalog) cachedPreview(ctx context.Context, id session.SessionID, maxMessages int, st os.FileInfo) (body string, err error) {
	if _, err := os.Stat(c.config.CachePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", sql.ErrNoRows
		}
		return "", err
	}
	db, err := c.open("ro")
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	err = db.QueryRowContext(ctx, `SELECT body FROM preview WHERE path=? AND id=?
		AND messages=? AND modified_ns=? AND size=?`, id.Path, id.HeaderID, maxMessages, timeNS(st.ModTime()), st.Size()).Scan(&body)
	return body, err
}

func (c *Catalog) storePreview(ctx context.Context, id session.SessionID, maxMessages int, st os.FileInfo, body string) error {
	return c.withWriter(ctx, func(db *sql.DB) error {
		return c.write(ctx, db, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO preview(path,id,modified_ns,size,messages,body)
				VALUES(?,?,?,?,?,?)`, id.Path, id.HeaderID, timeNS(st.ModTime()), st.Size(), maxMessages, body)
			return err
		})
	})
}
