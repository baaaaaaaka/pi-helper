package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	sqlite "modernc.org/sqlite"
)

const (
	DefaultBudget      = 512 << 20
	MinimumBudget      = 64 << 10
	legacyCacheVersion = 1
	cacheVersion       = 2
	sqliteCorrupt      = 11
	sqliteNotADB       = 26
	sqliteProbe        = "PRAGMA user_version"
	cacheBatch         = 256
	minCatalogEviction = 16
	maxBudgetPasses    = 64
	maxEvictionBatches = maxSessions/minCatalogEviction + maxSessions/cacheBatch + 1
	maxSessions        = 1 << 20
	RecentLimit        = 64
	busyMillis         = 250
)

type Config struct {
	Root, CachePath string
	Budget          int64
	Report          func(error)
}

type Catalog struct {
	config    Config
	cursor    string
	sweeps    int
	previewMu sync.Mutex
	previews  []savedPreview
}

func NewCatalog(config Config) (*Catalog, error) {
	if config.Root == "" || config.CachePath == "" {
		return nil, errors.New("history requires a sessions root and cache path")
	}
	var err error
	config.Root, err = filepath.Abs(config.Root)
	if err != nil {
		return nil, err
	}
	if canonical, err := filepath.EvalSymlinks(config.Root); err == nil {
		config.Root = canonical
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	config.CachePath, err = filepath.Abs(config.CachePath)
	if err != nil {
		return nil, err
	}
	if config.Budget == 0 {
		config.Budget = DefaultBudget
	}
	if config.Budget < MinimumBudget {
		return nil, fmt.Errorf("history cache budget must be at least %d bytes", MinimumBudget)
	}
	if config.Report == nil {
		config.Report = func(error) {}
	}
	return &Catalog{config: config}, nil
}

func (c *Catalog) report(err error) {
	if err != nil {
		c.config.Report(err)
	}
}

func (c *Catalog) open(mode string) (*sql.DB, error) {
	path := filepath.ToSlash(c.config.CachePath)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path}
	timeout := busyMillis
	if mode == "ro" {
		timeout = 0
	}
	params := url.Values{"mode": {mode}, "_pragma": {fmt.Sprintf("busy_timeout(%d)", timeout)}}
	u.RawQuery = params.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

const schema = `
PRAGMA auto_vacuum = FULL;
BEGIN;
CREATE TABLE IF NOT EXISTS meta (root TEXT NOT NULL PRIMARY KEY, stamp TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS catalog (
	path TEXT NOT NULL PRIMARY KEY, id TEXT NOT NULL, cwd TEXT NOT NULL, parent TEXT NOT NULL,
	name TEXT NOT NULL, prompt TEXT NOT NULL, messages INTEGER NOT NULL,
	created_ns INTEGER NOT NULL, modified_ns INTEGER NOT NULL, size INTEGER NOT NULL, title_proof TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS latest ON catalog(modified_ns DESC, path);
CREATE INDEX IF NOT EXISTS project_latest ON catalog(cwd, modified_ns DESC, path);
CREATE TABLE IF NOT EXISTS preview (
	path TEXT NOT NULL, id TEXT NOT NULL, modified_ns INTEGER NOT NULL, size INTEGER NOT NULL,
	messages INTEGER NOT NULL, body TEXT NOT NULL, PRIMARY KEY(path, id, messages)
);
CREATE INDEX IF NOT EXISTS preview_age ON preview(modified_ns, path);
PRAGMA user_version = 2;
COMMIT;
`

var errSchema = errors.New("unknown history cache schema")
var errWriterBusy = errors.New("history cache writer busy")

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func version(ctx context.Context, db rowQueryer) (int, error) {
	var v int
	err := db.QueryRowContext(ctx, sqliteProbe).Scan(&v)
	return v, err
}

func rebuildable(err error) bool {
	var e *sqlite.Error
	if errors.Is(err, errSchema) {
		return true
	}
	if !errors.As(err, &e) {
		return false
	}
	code := e.Code() & 0xff
	return code == sqliteCorrupt || code == sqliteNotADB
}

func (c *Catalog) writerDB(ctx context.Context) (*sql.DB, error) {
	if err := createPrivate(c.config.CachePath); err != nil {
		return nil, err
	}
	db, err := c.open("rwc")
	if err != nil {
		return nil, err
	}
	v, err := version(ctx, db)
	if err == nil && v == 0 {
		_, err = db.ExecContext(ctx, schema)
	}
	if err == nil && v == legacyCacheVersion {
		err = upgradeTitleCache(ctx, db)
	} else if err == nil && v != 0 && v != cacheVersion {
		err = errSchema
	}
	if err == nil {
		err = validateCacheSchema(ctx, db)
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func upgradeTitleCache(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `ALTER TABLE catalog ADD title_proof TEXT NOT NULL DEFAULT '';
        PRAGMA user_version = 2`); err != nil {
		return err
	}
	return tx.Commit()
}

func createPrivate(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

func validateCacheSchema(ctx context.Context, db *sql.DB) error {
	var n int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema
        WHERE type='table' AND name IN ('meta','catalog','preview')`).Scan(&n)
	if err == nil && n != 3 {
		return errSchema
	}
	return err
}

func (c *Catalog) withWriter(ctx context.Context, run func(*sql.DB) error) (err error) {
	if err := os.MkdirAll(filepath.Dir(c.config.CachePath), 0700); err != nil {
		return err
	}
	lock := flock.New(c.config.CachePath + ".lock")
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errWriterBusy
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	db, err := c.writerDB(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return run(db)
}

func (c *Catalog) discard(ctx context.Context) (err error) {
	lock := flock.New(c.config.CachePath + ".lock")
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errWriterBusy
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	db, err := c.open("ro")
	if err != nil {
		return err
	}
	v, probe := version(ctx, db)
	if probe == nil && v != cacheVersion {
		probe = errSchema
	}
	if probe == nil {
		probe = validateCacheSchema(ctx, db)
	}
	if probe == nil {
		var result string
		probe = db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&result)
		if probe == nil && result != "ok" {
			probe = errSchema
		}
	}
	closeErr := db.Close()
	if !rebuildable(probe) {
		return errors.Join(probe, closeErr)
	}
	if closeErr != nil {
		return closeErr
	}
	for _, suffix := range [...]string{"-journal", "-wal", "-shm", ""} {
		if err := os.Remove(c.config.CachePath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func timeNS(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func fromNS(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

func trim(ctx context.Context, tx *sql.Tx, budget int64) error {
	for range maxEvictionBatches {
		used, err := usedBytes(ctx, tx)
		if err != nil || used <= budget {
			return err
		}
		n, err := trimBatch(ctx, tx, used-budget)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
	}
	return errors.New("history cache exceeds its page budget")
}

func (c *Catalog) enforceBudget(ctx context.Context, db *sql.DB) error {
	for range maxBudgetPasses {
		used, err := usedBytes(ctx, db)
		if err != nil || used <= c.config.Budget {
			return err
		}
		// SQLite releases obsolete pointer-map pages at commit. A large
		// budget drop must compact in stages or those pages alone can
		// exceed the target within the transaction.
		target := max(c.config.Budget, used/2)
		if err := writeWithinBudget(ctx, db, target, func(*sql.Tx) error { return nil }); err != nil {
			return err
		}
	}
	return errors.New("history cache exceeded its budget compaction limit")
}

type rowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func usedBytes(ctx context.Context, tx rowReader) (n int64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT (p.page_count - f.freelist_count) * s.page_size
		FROM pragma_page_count p, pragma_freelist_count f, pragma_page_size s`).Scan(&n)
	return
}

func trimBatch(ctx context.Context, tx *sql.Tx, excess int64) (int64, error) {
	result, err := tx.ExecContext(ctx, `DELETE FROM preview WHERE rowid IN (
		SELECT rowid FROM preview ORDER BY modified_ns, path LIMIT ?)`, cacheBatch)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil || n > 0 {
		return n, err
	}
	// Use smaller batches near the limit to retain as much recent history as possible.
	const estimatedCatalogRowBytes = 512
	var rows int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1 FROM catalog LIMIT ?)", 2*cacheBatch).Scan(&rows); err != nil {
		return 0, err
	}
	batch := min(int64(cacheBatch), max(1, rows/2), max(int64(minCatalogEviction), excess/estimatedCatalogRowBytes))
	result, err = tx.ExecContext(ctx, `DELETE FROM catalog WHERE path IN (
		SELECT path FROM catalog ORDER BY modified_ns, path DESC LIMIT ?)`, batch)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (c *Catalog) write(ctx context.Context, db *sql.DB, run func(*sql.Tx) error) error {
	return writeWithinBudget(ctx, db, c.config.Budget, run)
}

func writeWithinBudget(ctx context.Context, db *sql.DB, budget int64, run func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := run(tx); err != nil {
		return joinRollback(err, tx)
	}
	if err := trim(ctx, tx, budget); err != nil {
		return joinRollback(err, tx)
	}
	return tx.Commit()
}

func joinRollback(err error, tx *sql.Tx) error {
	rollback := tx.Rollback()
	if errors.Is(rollback, sql.ErrTxDone) {
		return err
	}
	return errors.Join(err, rollback)
}
