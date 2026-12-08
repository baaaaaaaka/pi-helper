package store

// Earlier migration fixtures can retain this table when they reset user_version.
const unsupportedLevelsSchema = `CREATE TABLE IF NOT EXISTS unsupported_levels (
  model           TEXT NOT NULL,
  package_version TEXT NOT NULL,
  level           TEXT NOT NULL,
  observed_at     INTEGER NOT NULL,
  PRIMARY KEY (model, package_version, level)
) STRICT`

func (t *Tx) RecordUnsupportedLevel(model, version, level string) error {
	_, err := t.exec(`INSERT INTO unsupported_levels(model,package_version,level,observed_at)
VALUES(?,?,?,?) ON CONFLICT(model,package_version,level) DO NOTHING`, model, version, level, t.now)
	return err
}

func (t *Tx) UnsupportedLevel(model, version, level string) (bool, error) {
	var found bool
	err := t.row(`SELECT EXISTS(SELECT 1 FROM unsupported_levels
WHERE model=? AND package_version=? AND level=?)`, model, version, level).Scan(&found)
	return found, err
}
