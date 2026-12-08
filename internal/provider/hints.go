package provider

import (
	"context"
	"database/sql"
	"errors"
)

type ModelHints struct {
	DefaultModel             string
	DefaultThinkingLevel     Level
	Recommended, ProxyModels []string
}

// ModelHints reads published package metadata. Pi determines which models are available.
func (p *Manager) ModelHints(ctx context.Context, id string) (ModelHints, error) {
	db, err := p.readDB()
	if err != nil {
		return ModelHints{}, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT default_model,default_level,model,recommended_rank,requires_proxy
 FROM pih_provider JOIN pih_provider_model USING(provider,slot) WHERE slot=0 AND provider=?
 ORDER BY recommended_rank IS NULL,recommended_rank,model LIMIT ?`, id, maxModels+1)
	if err != nil {
		return ModelHints{}, err
	}
	defer rows.Close()
	var out ModelHints
	count := 0
	for rows.Next() {
		count++
		var model string
		var rank sql.NullInt64
		var proxy bool
		if err := rows.Scan(&out.DefaultModel, &out.DefaultThinkingLevel, &model, &rank, &proxy); err != nil {
			return ModelHints{}, err
		}
		if rank.Valid {
			out.Recommended = append(out.Recommended, model)
		}
		if proxy {
			out.ProxyModels = append(out.ProxyModels, model)
		}
	}
	if err := rows.Err(); err != nil {
		return ModelHints{}, err
	}
	if count == 0 {
		return ModelHints{}, ErrUninstalled
	}
	if count > maxModels {
		return ModelHints{}, errors.New("too many persisted model hints")
	}
	return out, nil
}

func saveModelHints(ctx context.Context, tx *sql.Tx, m Manifest) error {
	ranks := make(map[string]int, len(m.Recommended))
	for i, id := range m.Recommended {
		ranks[id] = i
	}
	for _, model := range m.Models {
		var rank sql.NullInt64
		if value, ok := ranks[model.ID]; ok {
			rank = sql.NullInt64{Int64: int64(value), Valid: true}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pih_provider_model VALUES(?,1,?,?,?)`,
			m.ID, model.ID, rank, model.RequiresProxy); err != nil {
			return err
		}
	}
	return nil
}
