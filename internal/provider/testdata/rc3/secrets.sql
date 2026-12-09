-- Schema from v0.0.1-rc.3:internal/secrets/store.go. Value is synthetic.
CREATE TABLE secrets(name TEXT PRIMARY KEY,value TEXT NOT NULL) STRICT;
INSERT INTO secrets VALUES('fixture-key','rc3-test-key');
