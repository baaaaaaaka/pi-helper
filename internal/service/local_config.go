package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const localSchema = "CREATE TABLE service(id INTEGER PRIMARY KEY CHECK(id=1), backend TEXT NOT NULL, enabled INTEGER NOT NULL CHECK(enabled IN (0,1)), executable TEXT NOT NULL, working_dir TEXT NOT NULL);" +
	"CREATE TABLE environment(name TEXT PRIMARY KEY, value TEXT NOT NULL);"

type localConfig struct {
	backend Backend
	enabled bool
	spec    Spec
}

func (m *Manager) localPath() string {
	return filepath.Join(m.cfg.StateDir, "local-supervisor.sqlite")
}

func (m *Manager) installLocal(ctx context.Context, spec Spec, backend Backend) error {
	local, err := m.readLocal(ctx)
	if errors.Is(err, os.ErrNotExist) {
		return m.writeLocal(ctx, localConfig{backend: backend, spec: spec})
	}
	if err != nil {
		return err
	}
	if local.spec.Executable == spec.Executable && local.spec.WorkingDir == spec.WorkingDir &&
		maps.Equal(local.spec.Environment, spec.Environment) {
		return nil
	}
	running, err := m.localStatus()
	if err != nil {
		return err
	}
	if running {
		return errors.New("stop the pih local supervisor before changing its configuration")
	}
	local.spec = spec
	return m.writeLocal(ctx, local)
}

func (m *Manager) readLocal(ctx context.Context) (cfg localConfig, err error) {
	path := m.localPath()
	data, err := os.Lstat(path)
	if err != nil {
		return cfg, err
	}
	if !data.Mode().IsRegular() || data.Size() > maxConfigBytes {
		return cfg, fmt.Errorf("invalid pih local supervisor configuration %s", path)
	}
	db, err := openLocal(path, "ro")
	if err != nil {
		return cfg, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	err = db.QueryRowContext(ctx, "SELECT backend,enabled,executable,working_dir FROM service WHERE id=1").
		Scan(&cfg.backend, &cfg.enabled, &cfg.spec.Executable, &cfg.spec.WorkingDir)
	if err != nil {
		return cfg, err
	}
	if cfg.backend != LocalSupervisor && (cfg.backend != WSLStartup || m.cfg.WSLDistro == "") {
		return cfg, fmt.Errorf("invalid pih local supervisor backend %q", cfg.backend)
	}
	cfg.spec.Environment, err = readLocalEnv(ctx, db)
	if err != nil {
		return cfg, err
	}
	return cfg, validateSpec(m.cfg.GOOS, cfg.spec)
}

func readLocalEnv(ctx context.Context, db *sql.DB) (env map[string]string, err error) {
	rows, err := db.QueryContext(ctx, "SELECT name,value FROM environment LIMIT ?", maxEnvironmentEntries+1)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	env = make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		env[k] = v
	}
	return env, rows.Err()
}

func openLocal(path, mode string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	slash := filepath.ToSlash(abs)
	if len(slash) >= 2 && slash[1] == ':' {
		slash = "/" + slash
	}
	uri := url.URL{Scheme: "file", Path: slash, RawQuery: "mode=" + mode}
	return sql.Open("sqlite", uri.String())
}

func (m *Manager) writeLocal(ctx context.Context, cfg localConfig) (err error) {
	path := m.localPath()
	f, err := os.CreateTemp(m.cfg.StateDir, ".pih-local-*.sqlite")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, removeConfig(f.Name())) }()
	if err := f.Close(); err != nil {
		return err
	}
	if err := encodeLocal(ctx, f.Name(), cfg); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func encodeLocal(ctx context.Context, path string, cfg localConfig) (err error) {
	db, err := openLocal(path, "rw")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, localSchema); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO service VALUES(1,?,?,?,?)", cfg.backend, cfg.enabled, cfg.spec.Executable, cfg.spec.WorkingDir); err != nil {
		return err
	}
	for k, v := range cfg.spec.Environment {
		if _, err := tx.ExecContext(ctx, "INSERT INTO environment VALUES(?,?)", k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}
