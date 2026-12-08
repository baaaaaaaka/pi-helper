package skills

import (
	"database/sql"
	"errors"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
)

func prepareConfigDatabase(path string) error {
	// The config store owns user_version and publishes the base schema.
	cfg, err := config.NewStore(path)
	if err != nil {
		return err
	}
	_, err = cfg.Load()
	return errors.Join(err, cfg.Close())
}

func initializeSkillTables(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range append(skillStoreSchema(), skillReviewSchema()...) {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	return tx.Commit()
}
