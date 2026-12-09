package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const (
	discoverBatch     = 1024
	maxDirectories    = 128 << 10
	maxDirBatches     = maxSessions/cacheBatch + 1
	maxDiscoveryCalls = maxSessions + maxDirectories
)

type candidate struct {
	path string
	stat os.FileInfo
}

func (c *Catalog) Initial(ctx context.Context, publish func([]Project)) ([]Project, error) {
	return c.refresh(ctx, publish)
}

func (c *Catalog) Refresh(ctx context.Context) ([]Project, error) {
	return c.refresh(ctx, nil)
}

func (c *Catalog) refresh(ctx context.Context, publish func([]Project)) (projects []Project, err error) {
	run := func(db *sql.DB) error {
		var err error
		projects, err = c.refreshDB(ctx, db, publish)
		return err
	}
	err = c.withWriter(ctx, run)
	if rebuildable(err) {
		c.report(err)
		if err = c.discard(ctx); err == nil {
			err = c.withWriter(ctx, run)
		}
	}
	if err == nil {
		return projects, nil
	}
	if ctx.Err() != nil {
		return projects, ctx.Err()
	}
	c.report(err)
	// A competing writer can already supply a usable page.
	if recent, readErr := c.Recent(ctx, ""); readErr == nil && len(recent) > 0 {
		return recent, nil
	}
	files, scanErr := c.discover(ctx)
	if scanErr != nil {
		return nil, errors.Join(err, scanErr)
	}
	recent, scanErr := c.summarizeCandidates(ctx, files[:min(len(files), RecentLimit)], nil)
	return group(recent), scanErr
}

func (c *Catalog) refreshDB(ctx context.Context, db *sql.DB, publish func([]Project)) ([]Project, error) {
	if err := c.enforceBudget(ctx, db); err != nil {
		return nil, err
	}
	stamp, err := directoryStamp(ctx, c.config.Root)
	if err != nil {
		return nil, err
	}
	last, err := c.scopeCache(ctx, db)
	if err != nil {
		return nil, err
	}
	if last == stamp {
		if err := c.refreshTracked(ctx, db); err != nil {
			return nil, err
		}
	} else if err := c.rebuild(ctx, db, stamp, publish); err != nil {
		return nil, err
	}
	rows, err := readRows(ctx, db, "ORDER BY modified_ns DESC, path LIMIT ?", maxSessions)
	return group(rows), err
}

func (c *Catalog) scopeCache(ctx context.Context, db *sql.DB) (string, error) {
	var root, stamp string
	err := db.QueryRowContext(ctx, "SELECT root, stamp FROM meta LIMIT 1").Scan(&root, &stamp)
	switch {
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return "", err
	case root == c.config.Root:
		return stamp, nil
	}
	c.cursor = ""
	return "", c.write(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM preview; DELETE FROM catalog; DELETE FROM meta;
            INSERT INTO meta(root, stamp) VALUES(?, '')`, c.config.Root)
		return err
	})
}

func (c *Catalog) rebuild(ctx context.Context, db *sql.DB, stamp string, publish func([]Project)) error {
	c.sweeps++
	files, err := c.discover(ctx)
	if err != nil {
		return err
	}
	rows, err := readRows(ctx, db, "LIMIT ?", maxSessions)
	if err != nil {
		return err
	}
	known := make(map[string]catalogRow, len(rows))
	for _, s := range rows {
		known[s.FilePath] = s
	}
	seen := make(map[string]struct{}, len(files))
	for _, f := range files {
		seen[f.path] = struct{}{}
	}
	if publish != nil {
		recent, err := c.summarizeCandidates(ctx, files[:min(len(files), RecentLimit)], known)
		if err != nil {
			return err
		}
		publish(group(recent))
	}
	if err := c.updateCandidates(ctx, db, files, known); err != nil {
		return err
	}
	var removed []string
	for path := range known {
		if _, ok := seen[path]; !ok {
			removed = append(removed, path)
		}
	}
	for start := 0; start < len(removed); start += cacheBatch {
		if err := c.writeRows(ctx, db, nil, removed[start:min(start+cacheBatch, len(removed))]); err != nil {
			return err
		}
	}
	return c.write(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO meta(root, stamp) VALUES(?,?)", c.config.Root, stamp)
		return err
	})
}

func (c *Catalog) refreshTracked(ctx context.Context, db *sql.DB) error {
	recent, err := readRows(ctx, db, "ORDER BY modified_ns DESC, path LIMIT ?", RecentLimit)
	if err != nil {
		return err
	}
	cold, err := readRows(ctx, db, "WHERE path>? ORDER BY path LIMIT ?", c.cursor, cacheBatch)
	if err != nil {
		return err
	}
	next := ""
	if len(cold) == cacheBatch {
		next = cold[len(cold)-1].FilePath
	}
	known := make(map[string]catalogRow, len(recent)+len(cold))
	for _, s := range append(recent, cold...) {
		known[s.FilePath] = s
	}
	files, removed, err := trackedFiles(known)
	if err != nil {
		return err
	}
	if err := c.updateCandidates(ctx, db, files, known); err != nil {
		return err
	}
	if err := c.writeRows(ctx, db, nil, removed); err != nil {
		return err
	}
	c.cursor = next
	return nil
}

func trackedFiles(known map[string]catalogRow) (files []candidate, removed []string, err error) {
	for path := range known {
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			removed = append(removed, path)
		case err != nil:
			return nil, nil, err
		default:
			files = append(files, candidate{path, info})
		}
	}
	return files, removed, nil
}

func (c *Catalog) updateCandidates(ctx context.Context, db *sql.DB, files []candidate, known map[string]catalogRow) error {
	for start := 0; start < len(files); start += cacheBatch {
		batch := files[start:min(start+cacheBatch, len(files))]
		var changed []candidate
		for _, file := range batch {
			if _, unchanged := existing(file, known); !unchanged {
				changed = append(changed, file)
			}
		}
		rows, err := c.summarizeCandidates(ctx, changed, known)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			if err := c.writeRows(ctx, db, rows, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func existing(f candidate, known map[string]catalogRow) (catalogRow, bool) {
	s, ok := known[f.path]
	return s, ok && s.size == f.stat.Size() && s.ModifiedAt.Equal(f.stat.ModTime())
}

func (c *Catalog) summarizeCandidates(ctx context.Context, files []candidate, known map[string]catalogRow) ([]catalogRow, error) {
	result := make([]catalogRow, 0, len(files))
	for _, f := range files {
		if row, ok := existing(f, known); ok {
			result = append(result, row)
			continue
		}
		row, err := summarizeCandidate(ctx, f, known[f.path])
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			c.report(fmt.Errorf("history summary %s: %w", f.path, err))
			continue
		}
		result = append(result, row)
	}
	return result, nil
}

func summarizeCandidate(ctx context.Context, f candidate, old catalogRow) (catalogRow, error) {
	if row, ok, err := appendedSummary(ctx, f, old); ok || err != nil {
		return row, err
	}
	s, err := readSummary(ctx, f.path, f.stat)
	if errors.Is(err, io.EOF) {
		// Directory time does not change when the writer completes the header.
		s = Session{FilePath: f.path, ModifiedAt: f.stat.ModTime()}
		return catalogRow{Session: s, size: f.stat.Size()}, nil
	}
	row := catalogRow{Session: s, size: f.stat.Size()}
	if err == nil && s.MessageCount == -1 {
		row.titleProof, err = appendTitleProof(f.path, row.size)
	}
	return row, err
}

func (c *Catalog) discover(ctx context.Context) (_ []candidate, err error) {
	d, err := session.NewDiscovery(c.config.Root)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, d.Close()) }()
	var files []candidate
	for range maxDiscoveryCalls {
		paths, done, err := d.Next(ctx, discoverBatch)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			st, err := os.Stat(path)
			if err == nil {
				files = append(files, candidate{path, st})
			} else if !errors.Is(err, fs.ErrNotExist) {
				c.report(err)
			}
		}
		if done {
			sort.Slice(files, func(i, j int) bool {
				a, b := files[i], files[j]
				if a.stat.ModTime().Equal(b.stat.ModTime()) {
					return a.path < b.path
				}
				return a.stat.ModTime().After(b.stat.ModTime())
			})
			return files, nil
		}
	}
	return nil, errors.New("history discovery exceeds its work limit")
}

type directory struct {
	name string
	time time.Time
}

func directoryStamp(ctx context.Context, path string) (_ string, err error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	dirs, err := projectDirectories(ctx, f)
	if err != nil {
		return "", err
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].name < dirs[j].name })
	h := sha256.New()
	fmt.Fprintf(h, "%q:%d\n", path, st.ModTime().UnixNano())
	for _, d := range dirs {
		fmt.Fprintf(h, "%q:%d\n", d.name, d.time.UnixNano())
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func projectDirectories(ctx context.Context, root *os.File) ([]directory, error) {
	var dirs []directory
	for range maxDirBatches {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := root.ReadDir(cacheBatch)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			info, err := e.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			dirs = append(dirs, directory{e.Name(), info.ModTime()})
		}
		if len(dirs) > maxDirectories {
			break
		}
		if errors.Is(err, io.EOF) {
			return dirs, nil
		}
	}
	return nil, errors.New("history directory count exceeds its work limit")
}
