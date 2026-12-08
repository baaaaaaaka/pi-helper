package config

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

func configTime(v time.Time) string {
	if v.IsZero() {
		return ""
	}
	return v.Format(time.RFC3339Nano)
}
func parseConfigTime(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, v)
}
func configSchema() []string {
	return []string{
		`CREATE TABLE config_header(id INTEGER PRIMARY KEY CHECK(id=1),version INTEGER NOT NULL,min_reader INTEGER NOT NULL,proxy_enabled INTEGER)`,
		`CREATE TABLE profiles(position INTEGER NOT NULL,id TEXT NOT NULL PRIMARY KEY,name TEXT NOT NULL,host TEXT NOT NULL,port INTEGER NOT NULL,user TEXT NOT NULL,route_target_host TEXT NOT NULL,route_target_port INTEGER NOT NULL,created_at TEXT NOT NULL)`,
		`CREATE TABLE instances(position INTEGER NOT NULL,id TEXT NOT NULL PRIMARY KEY,profile_id TEXT NOT NULL,kind TEXT NOT NULL,broker_id TEXT NOT NULL,broker_epoch TEXT NOT NULL,owner_token TEXT NOT NULL,owner_acquired_at TEXT NOT NULL,owner_last_seen_at TEXT NOT NULL,owner_lease_expires_at TEXT NOT NULL,recovery_budget_restart_window_started_at TEXT NOT NULL,recovery_budget_restart_attempts INTEGER NOT NULL,recovery_budget_request_window_started_at TEXT NOT NULL,recovery_budget_request_attempts INTEGER NOT NULL,recovery_budget_blocked INTEGER NOT NULL,recovery_budget_blocked_at TEXT NOT NULL,recovery_budget_last_reason TEXT NOT NULL,http_port INTEGER NOT NULL,socks_port INTEGER NOT NULL,daemon_pid INTEGER NOT NULL,started_at TEXT NOT NULL,last_seen_at TEXT NOT NULL)`,
		`CREATE INDEX profiles_position ON profiles(position,id)`,
		`CREATE INDEX instances_position ON instances(position,id)`,
		`CREATE INDEX instances_profile ON instances(profile_id,position,id)`,
		`CREATE TABLE ssh_args(profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,position INTEGER NOT NULL,value TEXT NOT NULL,PRIMARY KEY(profile_id,position))`,
	}
}

const headerColumns = `version,min_reader,proxy_enabled`
const headerPut = `INSERT INTO config_header(id,version,min_reader,proxy_enabled) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET version=excluded.version,min_reader=excluded.min_reader,proxy_enabled=excluded.proxy_enabled WHERE (id,version,min_reader,proxy_enabled) IS NOT (excluded.id,excluded.version,excluded.min_reader,excluded.proxy_enabled)`

func headerArgs(v Config) []any {
	return []any{1, v.Version, v.MinReader, v.ProxyEnabled}
}

func scanConfig(row interface{ Scan(...any) error }) (Config, error) {
	var v Config
	var enabled sql.NullBool
	err := row.Scan(&v.Version, &v.MinReader, &enabled)
	if enabled.Valid {
		v.ProxyEnabled = &enabled.Bool
	}
	return v, err
}

const profileColumns = `id,name,host,port,user,route_target_host,route_target_port,created_at`
const profilePut = `INSERT INTO profiles(position,id,name,host,port,user,route_target_host,route_target_port,created_at) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,host=excluded.host,port=excluded.port,user=excluded.user,route_target_host=excluded.route_target_host,route_target_port=excluded.route_target_port,created_at=excluded.created_at,position=excluded.position WHERE (position,id,name,host,port,user,route_target_host,route_target_port,created_at) IS NOT (excluded.position,excluded.id,excluded.name,excluded.host,excluded.port,excluded.user,excluded.route_target_host,excluded.route_target_port,excluded.created_at)`

func profileArgs(v Profile) []any {
	return []any{v.ID, v.Name, v.Host, v.Port, v.User, v.RouteTargetHost, v.RouteTargetPort, configTime(v.CreatedAt)}
}
func scanProfile(row interface{ Scan(...any) error }) (Profile, error) {
	var v Profile
	var created_at string
	err := row.Scan(&v.ID, &v.Name, &v.Host, &v.Port, &v.User, &v.RouteTargetHost, &v.RouteTargetPort, &created_at)
	if err != nil {
		return v, err
	}
	v.CreatedAt, err = parseConfigTime(created_at)
	if err != nil {
		return v, err
	}
	return v, nil
}

const instanceColumns = `id,profile_id,kind,broker_id,broker_epoch,owner_token,owner_acquired_at,owner_last_seen_at,owner_lease_expires_at,recovery_budget_restart_window_started_at,recovery_budget_restart_attempts,recovery_budget_request_window_started_at,recovery_budget_request_attempts,recovery_budget_blocked,recovery_budget_blocked_at,recovery_budget_last_reason,http_port,socks_port,daemon_pid,started_at,last_seen_at`
const instancePut = `INSERT INTO instances(position,id,profile_id,kind,broker_id,broker_epoch,owner_token,owner_acquired_at,owner_last_seen_at,owner_lease_expires_at,recovery_budget_restart_window_started_at,recovery_budget_restart_attempts,recovery_budget_request_window_started_at,recovery_budget_request_attempts,recovery_budget_blocked,recovery_budget_blocked_at,recovery_budget_last_reason,http_port,socks_port,daemon_pid,started_at,last_seen_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET profile_id=excluded.profile_id,kind=excluded.kind,broker_id=excluded.broker_id,broker_epoch=excluded.broker_epoch,owner_token=excluded.owner_token,owner_acquired_at=excluded.owner_acquired_at,owner_last_seen_at=excluded.owner_last_seen_at,owner_lease_expires_at=excluded.owner_lease_expires_at,recovery_budget_restart_window_started_at=excluded.recovery_budget_restart_window_started_at,recovery_budget_restart_attempts=excluded.recovery_budget_restart_attempts,recovery_budget_request_window_started_at=excluded.recovery_budget_request_window_started_at,recovery_budget_request_attempts=excluded.recovery_budget_request_attempts,recovery_budget_blocked=excluded.recovery_budget_blocked,recovery_budget_blocked_at=excluded.recovery_budget_blocked_at,recovery_budget_last_reason=excluded.recovery_budget_last_reason,http_port=excluded.http_port,socks_port=excluded.socks_port,daemon_pid=excluded.daemon_pid,started_at=excluded.started_at,last_seen_at=excluded.last_seen_at,position=excluded.position WHERE (position,id,profile_id,kind,broker_id,broker_epoch,owner_token,owner_acquired_at,owner_last_seen_at,owner_lease_expires_at,recovery_budget_restart_window_started_at,recovery_budget_restart_attempts,recovery_budget_request_window_started_at,recovery_budget_request_attempts,recovery_budget_blocked,recovery_budget_blocked_at,recovery_budget_last_reason,http_port,socks_port,daemon_pid,started_at,last_seen_at) IS NOT (excluded.position,excluded.id,excluded.profile_id,excluded.kind,excluded.broker_id,excluded.broker_epoch,excluded.owner_token,excluded.owner_acquired_at,excluded.owner_last_seen_at,excluded.owner_lease_expires_at,excluded.recovery_budget_restart_window_started_at,excluded.recovery_budget_restart_attempts,excluded.recovery_budget_request_window_started_at,excluded.recovery_budget_request_attempts,excluded.recovery_budget_blocked,excluded.recovery_budget_blocked_at,excluded.recovery_budget_last_reason,excluded.http_port,excluded.socks_port,excluded.daemon_pid,excluded.started_at,excluded.last_seen_at)`

// Existing rows keep their order. Exclude indexed profile_id unless it changes;
// assigning it unchanged still dirties listing indexes in SQLite.
const instanceUpdate = `UPDATE instances SET kind=?,broker_id=?,broker_epoch=?,owner_token=?,owner_acquired_at=?,owner_last_seen_at=?,owner_lease_expires_at=?,recovery_budget_restart_window_started_at=?,recovery_budget_restart_attempts=?,recovery_budget_request_window_started_at=?,recovery_budget_request_attempts=?,recovery_budget_blocked=?,recovery_budget_blocked_at=?,recovery_budget_last_reason=?,http_port=?,socks_port=?,daemon_pid=?,started_at=?,last_seen_at=? WHERE id=?`

func instanceArgs(v Instance) []any {
	return []any{v.ID, v.ProfileID, v.Kind, v.BrokerID, v.BrokerEpoch, v.OwnerToken, configTime(v.OwnerAcquiredAt), configTime(v.OwnerLastSeenAt), configTime(v.OwnerLeaseExpiresAt), configTime(v.RecoveryBudget.RestartWindowStartedAt), v.RecoveryBudget.RestartAttempts, configTime(v.RecoveryBudget.RequestWindowStartedAt), v.RecoveryBudget.RequestAttempts, v.RecoveryBudget.Blocked, configTime(v.RecoveryBudget.BlockedAt), v.RecoveryBudget.LastReason, v.HTTPPort, v.SocksPort, v.DaemonPID, configTime(v.StartedAt), configTime(v.LastSeenAt)}
}
func scanInstance(row interface{ Scan(...any) error }) (Instance, error) {
	var v Instance
	var owner_acquired_at string
	var owner_last_seen_at string
	var owner_lease_expires_at string
	var recovery_budget_restart_window_started_at string
	var recovery_budget_request_window_started_at string
	var recovery_budget_blocked_at string
	var started_at string
	var last_seen_at string
	err := row.Scan(&v.ID, &v.ProfileID, &v.Kind, &v.BrokerID, &v.BrokerEpoch, &v.OwnerToken, &owner_acquired_at, &owner_last_seen_at, &owner_lease_expires_at, &recovery_budget_restart_window_started_at, &v.RecoveryBudget.RestartAttempts, &recovery_budget_request_window_started_at, &v.RecoveryBudget.RequestAttempts, &v.RecoveryBudget.Blocked, &recovery_budget_blocked_at, &v.RecoveryBudget.LastReason, &v.HTTPPort, &v.SocksPort, &v.DaemonPID, &started_at, &last_seen_at)
	if err != nil {
		return v, err
	}
	v.OwnerAcquiredAt, err = parseConfigTime(owner_acquired_at)
	if err != nil {
		return v, err
	}
	v.OwnerLastSeenAt, err = parseConfigTime(owner_last_seen_at)
	if err != nil {
		return v, err
	}
	v.OwnerLeaseExpiresAt, err = parseConfigTime(owner_lease_expires_at)
	if err != nil {
		return v, err
	}
	v.RecoveryBudget.RestartWindowStartedAt, err = parseConfigTime(recovery_budget_restart_window_started_at)
	if err != nil {
		return v, err
	}
	v.RecoveryBudget.RequestWindowStartedAt, err = parseConfigTime(recovery_budget_request_window_started_at)
	if err != nil {
		return v, err
	}
	v.RecoveryBudget.BlockedAt, err = parseConfigTime(recovery_budget_blocked_at)
	if err != nil {
		return v, err
	}
	v.StartedAt, err = parseConfigTime(started_at)
	if err != nil {
		return v, err
	}
	v.LastSeenAt, err = parseConfigTime(last_seen_at)
	if err != nil {
		return v, err
	}
	return v, nil
}
func readConfigHeader(tx *sql.Tx) (Config, error) {
	v, err := scanConfig(tx.QueryRow(`SELECT ` + headerColumns + ` FROM config_header WHERE id=1`))
	if err != nil {
		return v, err
	}
	if v.MinReader > SupportedReaderVersion {
		return v, &StaleReaderError{FileMinReader: v.MinReader, Supported: SupportedReaderVersion, WriterVersion: v.Version}
	}
	return v, nil
}
func readProfileArgs(tx *sql.Tx, id string) ([]string, error) {
	var args []string
	rows, err := tx.Query(`SELECT value FROM ssh_args WHERE profile_id=? ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err = rows.Scan(&v); err != nil {
			return nil, err
		}
		args = append(args, v)
	}
	return args, rows.Err()
}
func readConfigTx(tx *sql.Tx) (Config, error) {
	cfg, err := readConfigHeader(tx)
	if err != nil {
		return cfg, err
	}
	rows, err := tx.Query(`SELECT ` + profileColumns + ` FROM profiles ORDER BY position,id`)
	if err != nil {
		return cfg, err
	}
	for rows.Next() {
		v, err := scanProfile(rows)
		if err != nil {
			rows.Close()
			return cfg, err
		}
		cfg.Profiles = append(cfg.Profiles, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return cfg, err
	}
	for i := range cfg.Profiles {
		cfg.Profiles[i].SSHArgs, err = readProfileArgs(tx, cfg.Profiles[i].ID)
		if err != nil {
			return cfg, err
		}
	}
	rows, err = tx.Query(`SELECT ` + instanceColumns + ` FROM instances ORDER BY position,id`)
	if err != nil {
		return cfg, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scanInstance(rows)
		if err != nil {
			return cfg, err
		}
		cfg.Instances = append(cfg.Instances, v)
	}
	return cfg, rows.Err()
}
func putProfile(tx *sql.Tx, position int, v Profile) error {
	old, err := readProfileArgs(tx, v.ID)
	if err != nil {
		return err
	}
	args := append([]any{position}, profileArgs(v)...)
	if _, err = tx.Exec(profilePut, args...); err != nil {
		return err
	}
	if slices.Equal(old, v.SSHArgs) {
		return nil
	}
	if _, err = tx.Exec(`DELETE FROM ssh_args WHERE profile_id=?`, v.ID); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO ssh_args VALUES(?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, arg := range v.SSHArgs {
		if _, err = stmt.Exec(v.ID, i, arg); err != nil {
			return err
		}
	}
	return nil
}

// ChangeSettings reads and updates only the singleton settings record. Collection
// edits have their own methods; a callback cannot accidentally replace them.
func (s *Store) ChangeSettings(fn func(*Config) error) error {
	return s.write(func(tx *sql.Tx) error {
		cfg, err := readConfigHeader(tx)
		if err != nil {
			return err
		}
		if err = fn(&cfg); err != nil {
			return err
		}
		if cfg.Profiles != nil || cfg.Instances != nil {
			return fmt.Errorf("ChangeSettings cannot edit profiles or instances")
		}
		cfg.Version, cfg.MinReader = CurrentVersion, MinReaderVersion
		_, err = tx.Exec(headerPut, headerArgs(cfg)...)
		return err
	})
}

func (s *Store) PutProfile(profile Profile) error {
	if profile.ID == "" {
		return fmt.Errorf("empty profile id")
	}
	return s.write(func(tx *sql.Tx) error {
		var position int
		err := tx.QueryRow(`SELECT position FROM profiles WHERE id=?`, profile.ID).Scan(&position)
		if err == sql.ErrNoRows {
			err = tx.QueryRow(`SELECT COALESCE(MAX(position)+1,0) FROM profiles`).Scan(&position)
		}
		if err != nil {
			return err
		}
		return putProfile(tx, position, profile)
	})
}
func saveConfigTx(tx *sql.Tx, v Config) error {
	old, err := readConfigHeader(tx)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if old.Version > CurrentVersion {
		return fmt.Errorf("refuse to overwrite newer config version %d", old.Version)
	}
	v.Version = CurrentVersion
	v.MinReader = MinReaderVersion
	if _, err = tx.Exec(headerPut, headerArgs(v)...); err != nil {
		return err
	}
	profiles := make(map[string]bool, len(v.Profiles))
	instances := make(map[string]bool, len(v.Instances))
	for i, p := range v.Profiles {
		if p.ID == "" || profiles[p.ID] {
			return fmt.Errorf("empty or duplicate profile id %q", p.ID)
		}
		profiles[p.ID] = true
		if err = putProfile(tx, i, p); err != nil {
			return err
		}
	}
	for i, inst := range v.Instances {
		if inst.ID == "" || instances[inst.ID] {
			return fmt.Errorf("empty or duplicate instance id %q", inst.ID)
		}
		instances[inst.ID] = true
		if _, err = tx.Exec(instancePut, append([]any{i}, instanceArgs(inst)...)...); err != nil {
			return err
		}
	}
	if err := removeMissing(tx, "profiles", profiles); err != nil {
		return err
	}
	return removeMissing(tx, "instances", instances)
}

func removeMissing(tx *sql.Tx, table string, keep map[string]bool) error {
	rows, err := tx.Query(`SELECT id FROM ` + table)
	if err != nil {
		return err
	}
	var removed []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if !keep[id] {
			removed = append(removed, id)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range removed {
		if _, err = tx.Exec(`DELETE FROM `+table+` WHERE id=?`, id); err != nil {
			return err
		}
	}
	return nil
}

var ErrInstanceNotFound = errors.New("proxy instance not found")

func (s *Store) ChangeInstance(id string, fn func(*Instance) error) error {
	return s.write(func(tx *sql.Tx) error {
		v, err := scanInstance(tx.QueryRow(`SELECT `+instanceColumns+` FROM instances WHERE id=?`, id))
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: %q", ErrInstanceNotFound, id)
		} else if err != nil {
			return err
		}
		before := instanceArgs(v)
		if err = fn(&v); err != nil {
			return err
		}
		if v.ID != id {
			return fmt.Errorf("cannot change instance identity")
		}
		after := instanceArgs(v)
		if before[1] != after[1] {
			if _, err = tx.Exec(`UPDATE instances SET profile_id=? WHERE id=?`, v.ProfileID, id); err != nil {
				return err
			}
		}
		if !slices.Equal(before[2:], after[2:]) {
			_, err = tx.Exec(instanceUpdate, append(after[2:], id)...)
		}
		return err
	})
}
func (s *Store) PutInstance(v Instance) error {
	return s.write(func(tx *sql.Tx) error {
		var position int
		err := tx.QueryRow(`SELECT position FROM instances WHERE id=?`, v.ID).Scan(&position)
		if err == sql.ErrNoRows {
			err = tx.QueryRow(`SELECT COALESCE(MAX(position),-1)+1 FROM instances`).Scan(&position)
		}
		if err != nil {
			return err
		}
		if v.ID == "" {
			return fmt.Errorf("empty instance id")
		}
		_, err = tx.Exec(instancePut, append([]any{position}, instanceArgs(v)...)...)
		return err
	})
}
func (s *Store) DeleteInstance(id string) error {
	return s.write(func(tx *sql.Tx) error { _, err := tx.Exec(`DELETE FROM instances WHERE id=?`, id); return err })
}

// DeleteUnchangedInstances commits one prune decision after external process
// inspection. A concurrent heartbeat, owner change or recovery block preserves
// that row. Callers perform no process inspection while the writer is held.
func (s *Store) DeleteUnchangedInstances(expected []Instance) (int, error) {
	if len(expected) == 0 {
		return 0, nil
	}
	removed := 0
	err := s.write(func(tx *sql.Tx) error {
		for _, old := range expected {
			current, err := scanInstance(tx.QueryRow(`SELECT `+instanceColumns+` FROM instances WHERE id=?`, old.ID))
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return err
			}
			if !slices.Equal(instanceArgs(old), instanceArgs(current)) {
				continue
			}
			if _, err = tx.Exec(`DELETE FROM instances WHERE id=?`, old.ID); err != nil {
				return err
			}
			removed++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}
func (s *Store) DeleteInstanceWhen(id string, check func(Instance) error) error {
	return s.write(func(tx *sql.Tx) error {
		v, err := scanInstance(tx.QueryRow(`SELECT `+instanceColumns+` FROM instances WHERE id=?`, id))
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: %q", ErrInstanceNotFound, id)
		}
		if err != nil {
			return err
		}
		if err = check(v); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM instances WHERE id=?`, id)
		return err
	})
}
func (s *Store) Instance(id string) (Instance, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureDB(); err != nil {
		return Instance{}, false, err
	}
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Instance{}, false, err
	}
	defer tx.Rollback()
	if _, err = readConfigHeader(tx); err != nil {
		return Instance{}, false, err
	}
	v, err := scanInstance(tx.QueryRow(`SELECT `+instanceColumns+` FROM instances WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return v, false, nil
	}
	if err != nil {
		return v, false, err
	}
	return v, true, tx.Commit()
}
