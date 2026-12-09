package config

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
)

// ErrStaleReader indicates the on-disk config requires a newer pih
// than this binary provides (a breaking schema change raised the reader floor
// above what this build supports). A caller that hits this MUST NOT write the
// config; a long-lived service should surface it loudly and let a newer binary
// take over rather than crash-loop.
var ErrStaleReader = errors.New("config requires a newer pih version")

// StaleReaderError carries the details behind ErrStaleReader. It satisfies
// errors.Is(err, ErrStaleReader).
type StaleReaderError struct {
	FileMinReader int
	Supported     int
	WriterVersion int
}

func (e *StaleReaderError) Error() string {
	return fmt.Sprintf(
		"config requires reader >= %d but this build supports <= %d (written by config version %d); upgrade pih",
		e.FileMinReader, e.Supported, e.WriterVersion,
	)
}

func (e *StaleReaderError) Is(target error) bool { return target == ErrStaleReader }

type Store struct {
	mu   sync.Mutex
	path string
	db   *sql.DB
}

func DefaultPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("get user config dir: %w", err)
	}
	return filepath.Join(base, "pih", "config.sqlite"), nil
}

func DefaultPathForHome(home string) (string, error) {
	home = strings.TrimSpace(home)
	if home == "" {
		return "", fmt.Errorf("empty home dir")
	}

	home = filepath.Clean(home)
	base := home
	switch runtime.GOOS {
	case "windows":
		base = filepath.Join(home, "AppData", "Roaming")
	case "darwin":
		base = filepath.Join(home, "Library", "Application Support")
	default:
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "pih", "config.sqlite"), nil
}

func NewStore(pathOverride string) (*Store, error) {
	path := strings.TrimSpace(pathOverride)
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	return &Store{path: path}, nil
}

func (s *Store) Path() string { return s.path }
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}
func (s *Store) ensureDB() error {
	if s.db != nil {
		return nil
	}
	db, err := sqlitestate.Open(s.path, false)
	if err != nil {
		return err
	}
	if err = initializeConfigDatabase(db); err != nil {
		db.Close()
		return err
	}
	s.db = db
	return nil
}
func (s *Store) Load() (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureDB(); err != nil {
		return Config{}, err
	}
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Config{}, err
	}
	defer tx.Rollback()
	cfg, err := readConfigTx(tx)
	if err != nil {
		return cfg, err
	}
	return cfg, tx.Commit()
}
func LoadPathReadOnly(path string) (Config, error) {
	return loadPathReadOnly(path, func(path string) (*sql.DB, error) {
		return sqlitestate.Open(path, true)
	})
}

func LoadPathReadOnlyNow(path string) (Config, error) {
	return loadPathReadOnly(path, sqlitestate.OpenReadOnlyNow)
}

func loadPathReadOnly(path string, open func(string) (*sql.DB, error)) (Config, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return Config{}, err
		}
	}
	if _, err := sqlitestate.Inspect(path); errors.Is(err, os.ErrNotExist) {
		return Config{Version: CurrentVersion, MinReader: MinReaderVersion}, nil
	} else if err != nil {
		return Config{}, err
	}
	db, err := open(path)
	if err != nil {
		return Config{}, err
	}
	defer db.Close()
	tx, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Config{}, err
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return Config{}, err
	}
	if version != 1 {
		return Config{}, fmt.Errorf("unsupported config database version %d", version)
	}
	cfg, err := readConfigTx(tx)
	if err != nil {
		return cfg, err
	}
	return cfg, tx.Commit()
}
func (s *Store) Save(cfg Config) error {
	return s.write(func(tx *sql.Tx) error { return saveConfigTx(tx, cfg) })
}
func (s *Store) Update(fn func(*Config) error) error {
	return s.write(func(tx *sql.Tx) error {
		cfg, err := readConfigTx(tx)
		if err != nil {
			return err
		}
		if err = fn(&cfg); err != nil {
			return err
		}
		return saveConfigTx(tx, cfg)
	})
}
func (s *Store) write(fn func(*sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureDB(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	header, err := readConfigHeader(tx)
	if err != nil {
		return err
	}
	if header.Version > CurrentVersion {
		return fmt.Errorf("refuse to overwrite newer config version %d", header.Version)
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
