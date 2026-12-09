package provider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
	"github.com/baaaaaaaka/pi-helper/internal/secrets"
)

func missingSecret(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, sql.ErrNoRows)
}

func (p *Manager) migrateSecret(ctx context.Context, store *secrets.Store, name string) error {
	known, err := hasSecretApproval(ctx, p.configPath, name)
	if err != nil || !known {
		return errors.Join(ErrUninstalled, err)
	}
	err = p.write(ctx, func(db *sql.DB) error {
		approval, err := readStatus(ctx, db, "secret", name)
		if err != nil {
			return err
		}
		if err := p.authorizeApproval(approval); err != nil {
			return err
		}
		return p.importApprovedSecret(ctx, db, store, approval)
	})
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrBusy) {
		return fmt.Errorf("upgrade secret %q: retry pih secret get after the provider write finishes: %w", name, err)
	}
	return fmt.Errorf("upgrade secret %q: restore the rc.1–rc.3 secrets.sqlite beside the approved config, or reapprove using the original package with pih provider add: %w", name, err)
}

func (p *Manager) importApprovedSecret(ctx context.Context, db *sql.DB, store *secrets.Store, approval Status) error {
	if err := p.checkModelsPath(ctx, db, approval.Provider); err != nil {
		return err
	}
	config, err := canonicalPublicationPath(p.configPath)
	if err != nil {
		return err
	}
	if err := checkLegacyOwners(ctx, config, approval.Secret); err != nil {
		return err
	}
	key, err := p.keys.ClaimLegacy(ctx, approval.Secret, config)
	if err != nil {
		return err
	}
	models, err := canonicalPublicationPath(p.modelsPath)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "INSERT OR IGNORE INTO pih_provider_models_path VALUES(?,?)", approval.Provider, models); err != nil {
		return err
	}
	return store.Import(ctx, approval.Secret, key)
}

const maxUpgradeDirectoryEntries = 4096

func checkLegacyOwners(ctx context.Context, config, name string) (err error) {
	dir := filepath.Dir(config)
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	entries, err := f.ReadDir(maxUpgradeDirectoryEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(entries) > maxUpgradeDirectoryEntries {
		return fmt.Errorf("too many files to identify the legacy secret owner in %s", dir)
	}
	// Old configurations could use any filename in the shared secret directory.
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if path == config || !entry.Type().IsRegular() {
			continue
		}
		candidate, err := legacyConfigCandidate(path)
		if err != nil {
			return err
		}
		if candidate {
			if err := checkOtherApproval(ctx, path, name); err != nil {
				return err
			}
		}
	}
	return nil
}

func legacyConfigCandidate(path string) (_ bool, err error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	var header [20]byte
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	// Publication locks are empty. On Windows even an EOF read can hit a byte-range lock.
	if info.Size() < int64(len(header)) {
		return false, nil
	}
	// Config databases use rollback journals. Skip unrelated files and WAL databases.
	if _, err := io.ReadFull(f, header[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return false, err
	}
	return string(header[:16]) == "SQLite format 3\x00" && header[18] == 1 && header[19] == 1, nil
}

func checkOtherApproval(ctx context.Context, path, name string) error {
	approved, err := hasSecretApproval(ctx, path, name)
	if err != nil {
		return fmt.Errorf("inspect possible legacy provider configuration %s: %w", path, err)
	}
	if approved {
		return fmt.Errorf("multiple configurations approved the same legacy secret, including %s", path)
	}
	return nil
}

func hasSecretApproval(ctx context.Context, path, name string) (_ bool, err error) {
	db, err := sqlitestate.OpenReadOnlyNow(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='pih_provider' AND type='table')").Scan(&exists); err != nil || !exists {
		return false, err
	}
	err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pih_provider WHERE secret=?)", name).Scan(&exists)
	return exists, err
}

// An rc.3 first install can have only a staged approval. Publish it before a
// managed Pi process takes its egress policy snapshot.
func (p *Manager) recoverLegacyPolicy(ctx context.Context, db *sql.DB) error {
	var journal, paths bool
	err := db.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM sqlite_schema WHERE name='pih_provider_publish'),
		EXISTS(SELECT 1 FROM sqlite_schema WHERE name='pih_provider_publish_path')`).Scan(&journal, &paths)
	if err != nil || !journal {
		return err
	}
	query := "SELECT EXISTS(SELECT 1 FROM pih_provider_publish WHERE id=1)"
	if paths {
		query = "SELECT EXISTS(SELECT 1 FROM pih_provider_publish j WHERE NOT EXISTS(SELECT 1 FROM pih_provider_publish_path p WHERE p.id=j.id))"
	}
	var pending bool
	if err := db.QueryRowContext(ctx, query).Scan(&pending); err != nil || !pending {
		return err
	}
	return p.Recover(ctx)
}

func (p *Manager) checkLegacyPublication(before, after string) error {
	staged, err := fileDigest(p.stagePath())
	if err != nil || staged == after && staged != "" {
		return err
	}
	current, err := fileDigest(p.modelsPath)
	if err != nil || current != "" && (current == before || current == after) {
		return err
	}
	return errors.New("cannot locate the rc.3 provider publication; use the original Pi agent directory with its models.json and staging file")
}
