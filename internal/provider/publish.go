package provider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
	"github.com/gofrs/flock"
)

type Change struct{ ModelsChanged bool }

type operation interface{ installMode() }
type install struct{ key string }
type update struct{}

func (install) installMode() {}
func (update) installMode()  {}

func (p *Manager) write(ctx context.Context, fn func(*sql.DB) error) (err error) {
	lock, err := lockPublication(p.configPath + ".pih-provider-lock")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	models, err := lockPublication(p.modelsPath + ".pih-lock")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, models.Close()) }()
	db, err := sqlitestate.Open(p.configPath, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return err
	}
	if err := p.recover(ctx, db); err != nil {
		return err
	}
	return fn(db)
}

func lockPublication(path string) (*flock.Flock, error) {
	lock := flock.New(path)
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrBusy
	}
	return lock, nil
}

func (p *Manager) apply(ctx context.Context, plan Plan, op operation, old *Status) (Change, error) {
	var change Change
	err := p.write(ctx, func(db *sql.DB) error {
		active, err := p.checkInstall(ctx, db, plan, old)
		if err != nil {
			return err
		}
		merged, err := p.merge(ctx, db, plan)
		if err != nil {
			return err
		}
		if add, ok := op.(install); ok {
			store, err := p.secretStore()
			if err != nil {
				return err
			}
			if err := store.Put(ctx, plan.manifest.Secret.Name, add.key); err != nil {
				return err
			}
		}
		if !merged.changed() && active.digest == plan.digest && merged.sameBase {
			if active.Notice == "" {
				return nil
			}
			return setNotice(ctx, db, active.Provider, "")
		}
		change, err = p.publish(ctx, db, plan, active.Origins, merged)
		return err
	})
	return change, err
}

func (p *Manager) checkInstall(ctx context.Context, db *sql.DB, plan Plan, old *Status) (Status, error) {
	m := plan.manifest
	active, err := readStatus(ctx, db, "provider", m.ID)
	if old != nil {
		if err != nil {
			return Status{}, err
		}
		if !sameStatus(active, *old) {
			return Status{}, ErrStale
		}
		return active, p.checkModelsPath(ctx, db, active.Provider)
	}
	if err == nil {
		return p.checkReapproval(ctx, db, plan, active)
	}
	if !errors.Is(err, ErrUninstalled) {
		return Status{}, err
	}
	_, err = readStatus(ctx, db, "secret", m.Secret.Name)
	if err == nil {
		return Status{}, errors.New("secret name already belongs to a provider")
	}
	if !errors.Is(err, ErrUninstalled) {
		return Status{}, err
	}
	var installed int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pih_provider WHERE slot=0`).Scan(&installed); err != nil {
		return Status{}, err
	}
	if installed >= maxProviders {
		return Status{}, errors.New("too many installed provider packages")
	}
	return Status{Origins: m.Origins}, nil
}

func (p *Manager) checkModelsPath(ctx context.Context, db *sql.DB, id string) error {
	current, err := canonicalPublicationPath(p.modelsPath)
	if err != nil {
		return err
	}
	var bound string
	err = db.QueryRowContext(ctx, "SELECT path FROM pih_provider_models_path WHERE provider=?", id).Scan(&bound)
	if errors.Is(err, sql.ErrNoRows) {
		doc, err := readDocument(p.modelsPath)
		if err != nil {
			return err
		}
		if _, ok := doc.providers[id]; !ok {
			return errors.New("installed provider is missing from this models.json")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if bound == current {
		return nil
	}
	resolved, err := canonicalPublicationPath(bound)
	if err != nil {
		return err
	}
	if resolved != current {
		return fmt.Errorf("provider is installed in %s", bound)
	}
	return nil
}

func (p *Manager) checkReapproval(ctx context.Context, db *sql.DB, plan Plan, active Status) (Status, error) {
	if err := p.checkModelsPath(ctx, db, active.Provider); err != nil {
		return Status{}, err
	}
	store, err := p.secretStore()
	if err != nil {
		return Status{}, err
	}
	_, err = store.Get(ctx, active.Secret, p.authorizeSecret)
	if err == nil || plan.source != active.Source || plan.manifest.Secret.Name != active.Secret {
		return Status{}, errors.New("provider package already installed")
	}
	if !missingSecret(err) {
		return Status{}, err
	}
	for _, origin := range plan.manifest.Origins {
		if !slices.Contains(active.Origins, origin) {
			return Status{}, ErrOrigin
		}
	}
	return active, nil
}

type mergeResult struct {
	before   string
	data     []byte
	base     ownership
	sameBase bool
}

func (m mergeResult) changed() bool { return m.data != nil }

func (p *Manager) merge(ctx context.Context, db *sql.DB, plan Plan) (mergeResult, error) {
	id := plan.manifest.ID
	doc, err := readDocument(p.modelsPath)
	if err != nil {
		return mergeResult{}, err
	}
	current, err := doc.provider(id)
	if err != nil {
		return mergeResult{}, err
	}
	base, err := readOwnership(ctx, db, id)
	if err != nil {
		return mergeResult{}, err
	}
	proposed, err := plan.manifest.piFields()
	if err != nil {
		return mergeResult{}, err
	}
	merged, next, err := mergeProvider(current, base, proposed)
	if err != nil {
		return mergeResult{}, err
	}
	result := mergeResult{before: doc.digest, base: next, sameBase: maps.Equal(base, next)}
	if !sameFields(current, merged) {
		result.data, err = doc.withProvider(id, merged)
	}
	return result, err
}

func (p *Manager) stagePath() string { return p.modelsPath + ".pih-stage" }

func (p *Manager) publish(ctx context.Context, db *sql.DB, plan Plan, origins []string, result mergeResult) (Change, error) {
	path, err := canonicalPublicationPath(p.modelsPath)
	if err != nil {
		return Change{}, err
	}
	after := result.before
	if result.changed() {
		if err := writeStage(p.stagePath(), result.data); err != nil {
			return Change{}, err
		}
		after = digest(result.data)
	}
	err = transaction(ctx, db, func(tx *sql.Tx) error {
		if err := saveLedger(ctx, tx, plan, origins, result.base); err != nil {
			return err
		}
		if !result.changed() {
			return finishPublication(ctx, tx, plan.manifest.ID, path, publishJournal)
		}
		return savePublication(ctx, tx, path, plan.manifest.ID, result.before, after)
	})
	if err != nil || !result.changed() {
		return Change{}, err
	}
	if err := p.recover(ctx, db); err != nil {
		return Change{}, err
	}
	return Change{ModelsChanged: true}, nil
}

func writeStage(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close(), syncDirectory(filepath.Dir(path)))
}

func transaction(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Recover completes or discards an interrupted publication before the next edit.
func (p *Manager) Recover(ctx context.Context) error {
	return p.write(ctx, func(*sql.DB) error { return nil })
}

func (p *Manager) recover(ctx context.Context, db *sql.DB) (err error) {
	var id, before, after string
	var path sql.NullString
	err = db.QueryRowContext(ctx, `SELECT provider,before,after,path FROM pih_provider_publish
 LEFT JOIN pih_provider_publish_path USING(id) WHERE id=1`).Scan(&id, &before, &after, &path)
	if errors.Is(err, sql.ErrNoRows) {
		return cleanPublication(p.stagePath())
	}
	if err != nil {
		return err
	}
	target := *p
	current, err := canonicalPublicationPath(p.modelsPath)
	if err != nil {
		return err
	}
	if !path.Valid {
		if err := target.checkLegacyPublication(before, after); err != nil {
			return err
		}
		path.String = current
	}
	if path.String != current {
		path.String, err = canonicalPublicationPath(path.String)
		if err != nil {
			return err
		}
	}
	if path.String != current {
		target.modelsPath = path.String
		lock, err := lockPublication(target.modelsPath + ".pih-lock")
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, lock.Close()) }()
	}
	decision, fileErr := target.recoverFile(before, after)
	if decision == "" || (fileErr != nil && !errors.Is(fileErr, errors.ErrUnsupported)) {
		return fileErr
	}
	return finishRecovery(ctx, db, target.stagePath(), id, path.String, decision, fileErr)
}

func finishRecovery(ctx context.Context, db *sql.DB, stage, id, path string, decision journalDecision, fileErr error) error {
	if err := transaction(ctx, db, func(tx *sql.Tx) error {
		return finishPublication(ctx, tx, id, path, decision)
	}); err != nil {
		return errors.Join(fileErr, err)
	}
	if decision == discardJournal && fileErr == nil {
		fileErr = ErrStale
	}
	return errors.Join(fileErr, cleanPublication(stage))
}

func finishPublication(ctx context.Context, tx *sql.Tx, id, path string, decision journalDecision) error {
	if decision == publishJournal {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO pih_provider_models_path VALUES(?,?)", id, path); err != nil {
			return err
		}
	}
	return finishLedger(ctx, tx, id, decision)
}

func (p *Manager) recoverFile(before, after string) (journalDecision, error) {
	stage := p.stagePath()
	if decision, err := checkDisplaced(stage, p.modelsPath, before, after); decision != "" || err != nil {
		return decision, err
	}
	staged, err := fileDigest(stage)
	if err != nil {
		return "", err
	}
	if staged != "" && staged != after {
		return checkEditedFirstPublication(stage, p.modelsPath, before)
	}
	current, err := fileDigest(p.modelsPath)
	if err != nil {
		return "", err
	}
	if staged == "" {
		if current == before {
			return discardJournal, nil
		}
		// Rename consumes staging. Later user edits keep the published ownership.
		return publishJournal, syncDirectory(filepath.Dir(p.modelsPath))
	}
	if current == after {
		return publishJournal, nil
	}
	if current != before {
		return discardJournal, nil
	}
	return p.publishStaged(stage, before, after)
}

func (p *Manager) publishStaged(stage, before, after string) (journalDecision, error) {
	if err := replaceModels(p.exchange, stage, p.modelsPath, before, after); err != nil {
		if errors.Is(err, ErrStale) {
			return discardJournal, nil
		}
		failure := fmt.Errorf("publish models.json: %w", err)
		if errors.Is(err, errors.ErrUnsupported) {
			return discardJournal, failure
		}
		return "", failure
	}
	if decision, err := checkDisplaced(stage, p.modelsPath, before, after); decision != "" || err != nil {
		return decision, err
	}
	return publishJournal, syncDirectory(filepath.Dir(p.modelsPath))
}

func checkEditedFirstPublication(stage, target, before string) (journalDecision, error) {
	if before == "" {
		staged, err := os.Stat(stage)
		if err != nil {
			return "", err
		}
		published, err := os.Stat(target)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err == nil && os.SameFile(staged, published) {
			return publishJournal, syncDirectory(filepath.Dir(target))
		}
	}
	return "", errors.New("provider publish staging checksum mismatch")
}

func fileDigest(path string) (string, error) {
	data, err := readFile(path, maxModelsFile)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return digest(data), nil
}

func removeStage(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("provider staging path is not a regular file")
	}
	return os.Remove(path)
}
