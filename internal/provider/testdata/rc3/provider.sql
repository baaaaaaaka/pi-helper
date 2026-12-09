-- Schema from v0.0.1-rc.3:internal/provider/ledger.go. Values are synthetic.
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
CREATE TABLE IF NOT EXISTS pih_provider_publish (
 id INTEGER PRIMARY KEY CHECK(id=1), provider TEXT NOT NULL, before TEXT NOT NULL, after TEXT NOT NULL
) STRICT;
INSERT INTO pih_provider VALUES('fake',0,'1','./fixture-provider.json','fixture-key','fixture-digest','','probe','medium');
INSERT INTO pih_provider_origin VALUES('fake',0,'https://model.example');
INSERT INTO pih_provider_model VALUES('fake',0,'probe',0,0);
INSERT INTO pih_provider_field VALUES('fake',0,'','baseUrl','"https://model.example/v1"');
INSERT INTO pih_provider_field VALUES('fake',0,'','apiKey','"!pih secret get fixture-key"');
