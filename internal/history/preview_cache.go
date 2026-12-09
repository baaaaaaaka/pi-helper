package history

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"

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
	state, err := scanPreview(ctx, id, st, c.takePreview(id, st))
	if err != nil {
		return "", err
	}
	messages, err := state.tree.branch(ctx, id.Path, maxMessages)
	if err != nil {
		return "", err
	}
	body = FormatPreviewMessages(messages, 0)
	after, err := os.Stat(id.Path)
	if err != nil {
		return "", err
	}
	stable := samePreviewVersion(st, after)
	if stable || (os.SameFile(st, after) && after.Size() > st.Size()) {
		c.rememberPreview(state)
	}
	if stable && len(body) < min(int(c.config.Budget)/4, PreviewMaxBytes) {
		err := c.storePreview(ctx, id, maxMessages, st, body)
		if err != nil && !errors.Is(err, errWriterBusy) {
			c.report(err)
		}
	}
	return body, nil
}

func samePreviewVersion(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (c *Catalog) takePreview(id session.SessionID, st os.FileInfo) savedPreview {
	c.previewMu.Lock()
	defer c.previewMu.Unlock()
	for i, state := range c.previews {
		if state.id != id {
			continue
		}
		c.previews = slices.Delete(c.previews, i, i+1)
		if samePreviewVersion(state.stat, st) || (os.SameFile(state.stat, st) && st.Size() > state.stat.Size()) {
			return state
		}
		break
	}
	return savedPreview{}
}

func (s savedPreview) cost() int {
	extra := 0
	if s.reader != nil {
		extra = previewReaderBytes
	}
	return s.tree.cost() + extra
}

func (c *Catalog) rememberPreview(state savedPreview) {
	const maxCachedTrees = 6
	if state.cp.Offset == 0 || state.cost() > PreviewMaxBytes {
		return
	}
	c.previewMu.Lock()
	defer c.previewMu.Unlock()
	c.previews = slices.DeleteFunc(c.previews, func(old savedPreview) bool { return old.id == state.id })
	remaining, cost := 0, state.cost()
	for _, old := range c.previews[:min(len(c.previews), maxCachedTrees-1)] {
		cost += old.cost()
		if cost > PreviewMaxBytes {
			break
		}
		remaining++
	}
	clear(c.previews[remaining:])
	c.previews = append(c.previews[:remaining], savedPreview{})
	copy(c.previews[1:], c.previews)
	c.previews[0] = state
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
