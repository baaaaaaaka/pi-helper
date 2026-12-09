-- Schema from v0.0.1-rc.3:internal/proxy/config/sqlite.go.
CREATE TABLE config_header(id INTEGER PRIMARY KEY CHECK(id=1),version INTEGER NOT NULL,min_reader INTEGER NOT NULL,proxy_enabled INTEGER);
CREATE TABLE profiles(position INTEGER NOT NULL,id TEXT NOT NULL PRIMARY KEY,name TEXT NOT NULL,host TEXT NOT NULL,port INTEGER NOT NULL,user TEXT NOT NULL,route_target_host TEXT NOT NULL,route_target_port INTEGER NOT NULL,created_at TEXT NOT NULL);
CREATE TABLE instances(position INTEGER NOT NULL,id TEXT NOT NULL PRIMARY KEY,profile_id TEXT NOT NULL,kind TEXT NOT NULL,broker_id TEXT NOT NULL,broker_epoch TEXT NOT NULL,owner_token TEXT NOT NULL,owner_acquired_at TEXT NOT NULL,owner_last_seen_at TEXT NOT NULL,owner_lease_expires_at TEXT NOT NULL,recovery_budget_restart_window_started_at TEXT NOT NULL,recovery_budget_restart_attempts INTEGER NOT NULL,recovery_budget_request_window_started_at TEXT NOT NULL,recovery_budget_request_attempts INTEGER NOT NULL,recovery_budget_blocked INTEGER NOT NULL,recovery_budget_blocked_at TEXT NOT NULL,recovery_budget_last_reason TEXT NOT NULL,http_port INTEGER NOT NULL,socks_port INTEGER NOT NULL,daemon_pid INTEGER NOT NULL,started_at TEXT NOT NULL,last_seen_at TEXT NOT NULL);
CREATE INDEX profiles_position ON profiles(position,id);
CREATE INDEX instances_position ON instances(position,id);
CREATE INDEX instances_profile ON instances(profile_id,position,id);
CREATE TABLE ssh_args(profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,position INTEGER NOT NULL,value TEXT NOT NULL,PRIMARY KEY(profile_id,position));
INSERT INTO config_header VALUES(1,1,1,0);
INSERT INTO profiles VALUES(0,'upgrade-profile','Existing route','proxy.invalid',22,'fixture','',0,'');
PRAGMA user_version=1;
