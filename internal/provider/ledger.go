package provider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
)

const maxSourceBytes = 4096

const schema = `
CREATE TABLE IF NOT EXISTS pih_provider (
 provider TEXT NOT NULL, slot INTEGER NOT NULL CHECK(slot IN (0,1)),
 version TEXT NOT NULL, source TEXT NOT NULL, secret TEXT NOT NULL,
 digest TEXT NOT NULL, notice TEXT NOT NULL DEFAULT '',
 default_model TEXT NOT NULL, default_level TEXT NOT NULL,
 PRIMARY KEY(provider,slot), UNIQUE(secret,slot)
) STRICT;
CREATE TABLE IF NOT EXISTS pih_provider_origin (
 provider TEXT NOT NULL, slot INTEGER NOT NULL, origin TEXT NOT NULL,
 PRIMARY KEY(provider,slot,origin)
) STRICT;
CREATE TABLE IF NOT EXISTS pih_provider_field (
 provider TEXT NOT NULL, slot INTEGER NOT NULL, model TEXT NOT NULL,
 field TEXT NOT NULL, baseline TEXT NOT NULL,
 PRIMARY KEY(provider,slot,model,field)
) STRICT;
CREATE TABLE IF NOT EXISTS pih_provider_model (
 provider TEXT NOT NULL, slot INTEGER NOT NULL, model TEXT NOT NULL,
 recommended_rank INTEGER, requires_proxy INTEGER NOT NULL CHECK(requires_proxy IN (0,1)),
 PRIMARY KEY(provider,slot,model)
) STRICT;
CREATE TABLE IF NOT EXISTS pih_provider_schedule (
 provider TEXT PRIMARY KEY, next_attempt_at INTEGER NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS pih_provider_models_path (
 provider TEXT PRIMARY KEY, path TEXT NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS pih_provider_publish (
 id INTEGER PRIMARY KEY CHECK(id=1), provider TEXT NOT NULL, before TEXT NOT NULL, after TEXT NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS pih_provider_publish_path (
 id INTEGER PRIMARY KEY REFERENCES pih_provider_publish(id) ON DELETE CASCADE, path TEXT NOT NULL
) STRICT;`

const outsideNotice = "package update requests an unapproved origin"

type Status struct {
	Provider, Version, Source, Secret, Notice string
	Origins                                   []string
	digest                                    string
}

func (p *Manager) Status(ctx context.Context, id string) (Status, error) {
	db, err := p.readDB()
	if err != nil {
		return Status{}, err
	}
	defer db.Close()
	return readStatus(ctx, db, "provider", id)
}

type Policy struct {
	Provider string   `json:"provider"`
	Origins  []string `json:"origins"`
}

// Policies returns the active approval snapshot for a managed process.
func (p *Manager) Policies(ctx context.Context) ([]Policy, error) {
	db, err := p.readDB()
	if errors.Is(err, os.ErrNotExist) {
		return []Policy{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='pih_provider_origin' AND type='table')`).Scan(&exists); err != nil || !exists {
		return []Policy{}, err
	}
	if err := p.recoverLegacyPolicy(ctx, db); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT provider,origin FROM pih_provider_origin WHERE slot=0 ORDER BY provider,origin LIMIT ?`, maxProviders*maxOrigins+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Policy, 0)
	for rows.Next() {
		var id, origin string
		if err := rows.Scan(&id, &origin); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Provider != id {
			out = append(out, Policy{Provider: id})
		}
		policy := &out[len(out)-1]
		policy.Origins = append(policy.Origins, origin)
		if len(out) > maxProviders || len(policy.Origins) > maxOrigins {
			return nil, errors.New("too many provider policies")
		}
	}
	return out, rows.Err()
}

func readStatus(ctx context.Context, db *sql.DB, column, value string) (Status, error) {
	query := `SELECT provider,version,source,secret,notice,digest,origin FROM pih_provider
 LEFT JOIN pih_provider_origin USING(provider,slot) WHERE slot=0 AND pih_provider.` + column + `=?
 ORDER BY origin LIMIT ?`
	rows, err := db.QueryContext(ctx, query, value, maxOrigins+1)
	if err != nil {
		return Status{}, err
	}
	defer rows.Close()
	var s Status
	for rows.Next() {
		var origin string
		if err := rows.Scan(&s.Provider, &s.Version, &s.Source, &s.Secret, &s.Notice, &s.digest, &origin); err != nil {
			return Status{}, err
		}
		s.Origins = append(s.Origins, origin)
	}
	if err := rows.Err(); err != nil {
		return Status{}, err
	}
	if s.Provider == "" {
		return Status{}, ErrUninstalled
	}
	if len(s.Origins) > maxOrigins {
		return Status{}, errors.New("too many persisted provider origins")
	}
	return s, nil
}

func readOwnership(ctx context.Context, db *sql.DB, id string) (ownership, error) {
	const limit = maxModels*maxFields + maxFields
	rows, err := db.QueryContext(ctx, `SELECT model,field,baseline FROM pih_provider_field WHERE provider=? AND slot=0 LIMIT ?`, id, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	base := make(ownership)
	for rows.Next() {
		var path fieldPath
		var value string
		if err := rows.Scan(&path.model, &path.field, &value); err != nil {
			return nil, err
		}
		base[path] = value
	}
	if len(base) > limit {
		return nil, errors.New("too many persisted provider fields")
	}
	return base, rows.Err()
}

func (p *Manager) markOutside(ctx context.Context, old Status) error {
	return p.write(ctx, func(db *sql.DB) error {
		active, err := readStatus(ctx, db, "provider", old.Provider)
		if err != nil {
			return err
		}
		if active.digest != old.digest {
			return ErrStale
		}
		return setNotice(ctx, db, old.Provider, outsideNotice)
	})
}

func setNotice(ctx context.Context, db *sql.DB, id, message string) error {
	_, err := db.ExecContext(ctx, `UPDATE pih_provider SET notice=? WHERE provider=? AND slot=0 AND notice<>?`, message, id, message)
	return err
}

func saveLedger(ctx context.Context, tx *sql.Tx, plan Plan, origins []string, base ownership) error {
	m := plan.manifest
	if _, err := tx.ExecContext(ctx, `INSERT INTO pih_provider(provider,slot,version,source,secret,digest,default_model,default_level) VALUES(?,1,?,?,?,?,?,?)`,
		m.ID, m.Version, plan.source, m.Secret.Name, plan.digest, m.DefaultModel, m.DefaultThinkingLevel); err != nil {
		return err
	}
	for _, origin := range origins {
		if _, err := tx.ExecContext(ctx, `INSERT INTO pih_provider_origin VALUES(?,1,?)`, m.ID, origin); err != nil {
			return err
		}
	}
	for path, value := range base {
		if _, err := tx.ExecContext(ctx, `INSERT INTO pih_provider_field VALUES(?,1,?,?,?)`, m.ID, path.model, path.field, value); err != nil {
			return err
		}
	}
	return saveModelHints(ctx, tx, m)
}

type journalDecision string

func savePublication(ctx context.Context, tx *sql.Tx, path, provider, before, after string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO pih_provider_publish VALUES(1,?,?,?)`, provider, before, after); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO pih_provider_publish_path VALUES(1,?)`, path)
	return err
}

const (
	publishJournal journalDecision = "publish"
	discardJournal journalDecision = "discard"
)

func finishLedger(ctx context.Context, tx *sql.Tx, id string, decision journalDecision) error {
	for _, table := range []string{"pih_provider", "pih_provider_origin", "pih_provider_field", "pih_provider_model"} {
		if err := finishTable(ctx, tx, table, id, decision); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM pih_provider_publish WHERE id=1`)
	return err
}

func finishTable(ctx context.Context, tx *sql.Tx, table, id string, decision journalDecision) error {
	slot := 1
	if decision == publishJournal {
		slot = 0
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE provider=? AND slot=?", table), id, slot); err != nil {
		return err
	}
	if decision == discardJournal {
		return nil
	}
	_, err := tx.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET slot=0 WHERE provider=? AND slot=1", table), id)
	return err
}

func sameStatus(a, b Status) bool {
	return a.digest == b.digest && a.Provider == b.Provider && a.Source == b.Source && slices.Equal(a.Origins, b.Origins)
}
