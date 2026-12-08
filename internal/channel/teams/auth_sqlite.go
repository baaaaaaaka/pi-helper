package teams

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/channel/teams/sqlitestate"
)

// TokenLocation names a row, not a file containing a serialized token. A
// profile's full/read/chat-write credentials share one database.
type TokenLocation struct{ Database, Slot string }

func (p TokenLocation) String() string { return p.Database + "#" + p.Slot }

func authDatabasePath(path string) string {
	if strings.EqualFold(filepath.Ext(path), ".sqlite") {
		return path
	}
	return path + ".sqlite"
}
func openAuthConfig(path string) (*sql.DB, error) {
	path = authDatabasePath(path)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sqlitestate.Open(path, false)
	if err != nil {
		return nil, err
	}
	if err = initAuthSchema(db, authProfileDDL); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

const authProfileCols = `tenant_id,read_client_id,read_scopes,full_client_id,full_scopes,chat_write_client_id,chat_write_scopes`
const authProfilePut = `INSERT INTO auth_profiles(profile,tenant_id,read_client_id,read_scopes,full_client_id,full_scopes,chat_write_client_id,chat_write_scopes) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(profile) DO UPDATE SET tenant_id=excluded.tenant_id,read_client_id=excluded.read_client_id,read_scopes=excluded.read_scopes,full_client_id=excluded.full_client_id,full_scopes=excluded.full_scopes,chat_write_client_id=excluded.chat_write_client_id,chat_write_scopes=excluded.chat_write_scopes WHERE (tenant_id,read_client_id,read_scopes,full_client_id,full_scopes,chat_write_client_id,chat_write_scopes) IS NOT (excluded.tenant_id,excluded.read_client_id,excluded.read_scopes,excluded.full_client_id,excluded.full_scopes,excluded.chat_write_client_id,excluded.chat_write_scopes)`

func authProfileArgs(name string, p authProfile) []any {
	return []any{name, p.TenantID, p.Read.ClientID, p.Read.Scopes, p.Full.ClientID, p.Full.Scopes, p.ChatWrite.ClientID, p.ChatWrite.Scopes}
}
func scanAuthProfile(row interface{ Scan(...any) error }) (authProfile, error) {
	var p authProfile
	err := row.Scan(&p.TenantID, &p.Read.ClientID, &p.Read.Scopes, &p.Full.ClientID, &p.Full.Scopes, &p.ChatWrite.ClientID, &p.ChatWrite.Scopes)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	return p, err
}
func loadNativeAuthConfig(path, profile string) (authFile, error) {
	db, err := openAuthConfig(path)
	if err != nil {
		return authFile{}, err
	}
	defer db.Close()
	tx, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return authFile{}, err
	}
	defer tx.Rollback()
	global, err := scanAuthProfile(tx.QueryRow(`SELECT ` + authProfileCols + ` FROM auth_profiles WHERE profile=''`))
	if err != nil {
		return authFile{}, err
	}
	p, err := scanAuthProfile(tx.QueryRow(`SELECT `+authProfileCols+` FROM auth_profiles WHERE profile=?`, profile))
	if err != nil {
		return authFile{}, err
	}
	file := authFile{TenantID: global.TenantID, Read: global.Read, Full: global.Full, ChatWrite: global.ChatWrite, Profiles: map[string]authProfile{profile: p}}
	return file, tx.Commit()
}

// ReadConfiguredTenant resolves the full credential's tenant without opening token stores.
func ReadConfiguredTenant(profile string) (_ string, err error) {
	if tenant := first(os.Getenv("PIH_TEAMS_FULL_TENANT_ID"), os.Getenv("PIH_TEAMS_TENANT_ID")); tenant != "" {
		return tenant, nil
	}
	path, err := AuthConfigPath()
	if err != nil {
		return "", err
	}
	db, err := sqlitestate.Open(path, true)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var tenant string
	err = db.QueryRow(`SELECT COALESCE(
 (SELECT NULLIF(TRIM(tenant_id),'') FROM auth_profiles WHERE profile=?),
 (SELECT NULLIF(TRIM(tenant_id),'') FROM auth_profiles WHERE profile=''), '')`, profile).Scan(&tenant)
	return tenant, err
}

// UpdateAuthConfig updates only supported defaults; profile-specific rows and
// the other credential kinds stay untouched in the same business transaction.
func UpdateAuthConfig(path string, set map[string]string) error {
	db, err := openAuthConfig(path)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := scanAuthProfile(tx.QueryRow(`SELECT ` + authProfileCols + ` FROM auth_profiles WHERE profile=''`))
	if err != nil {
		return err
	}
	for key, value := range set {
		value = strings.TrimSpace(value)
		switch key {
		case "tenant_id":
			p.TenantID = value
		case "client_id":
			p.Full.ClientID = value
		case "scopes":
			p.Full.Scopes = value
		case "read_client_id":
			p.Read.ClientID = value
		case "read_scopes":
			p.Read.Scopes = value
		default:
			return fmt.Errorf("unsupported Teams auth setting %q", key)
		}
	}
	if _, err = tx.Exec(authProfilePut, authProfileArgs("", p)...); err != nil {
		return err
	}
	return tx.Commit()
}

const tokenCols = `access_token,refresh_token,expires_at,expires_in,scope,token_type`
const tokenPut = `INSERT INTO tokens(slot,access_token,refresh_token,expires_at,expires_in,scope,token_type) VALUES(?,?,?,?,?,?,?) ON CONFLICT(slot) DO UPDATE SET access_token=excluded.access_token,refresh_token=excluded.refresh_token,expires_at=excluded.expires_at,expires_in=excluded.expires_in,scope=excluded.scope,token_type=excluded.token_type WHERE (access_token,refresh_token,expires_at,expires_in,scope,token_type) IS NOT (excluded.access_token,excluded.refresh_token,excluded.expires_at,excluded.expires_in,excluded.scope,excluded.token_type)`

func tokenArgs(slot string, t TokenCache) []any {
	return []any{slot, t.AccessToken, t.RefreshToken, t.ExpiresAt, t.ExpiresIn, t.Scope, t.TokenType}
}

type tokenStore struct{ db *sql.DB }

func openTokens(path string) (*tokenStore, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sqlitestate.Open(path, false)
	if err != nil {
		return nil, err
	}
	if err = initAuthSchema(db, tokenDDL); err != nil {
		db.Close()
		return nil, err
	}
	return &tokenStore{db: db}, nil
}
func checkTokenVersion(db *sql.DB) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v != 1 {
		return fmt.Errorf("unsupported Teams token database version %d", v)
	}
	return nil
}

func openExistingTokens(path string) (*tokenStore, error) {
	db, err := sqlitestate.OpenExisting(path)
	if err != nil {
		return nil, err
	}
	if err = checkTokenVersion(db); err != nil {
		db.Close()
		return nil, err
	}
	return &tokenStore{db: db}, nil
}
func readNativeToken(db *sql.DB, slot string) (TokenCache, error) {
	var t TokenCache
	err := db.QueryRow(`SELECT `+tokenCols+` FROM tokens WHERE slot=?`, slot).Scan(&t.AccessToken, &t.RefreshToken, &t.ExpiresAt, &t.ExpiresIn, &t.Scope, &t.TokenType)
	if errors.Is(err, sql.ErrNoRows) {
		err = os.ErrNotExist
	}
	return t, err
}
func ReadTokenCache(p TokenLocation) (TokenCache, error) {
	db, err := sqlitestate.Open(p.Database, true)
	if err != nil {
		return TokenCache{}, err
	}
	defer db.Close()
	if err = checkTokenVersion(db); err != nil {
		return TokenCache{}, err
	}
	return readNativeToken(db, p.Slot)
}
func WriteTokenCache(p TokenLocation, t TokenCache) error {
	if strings.TrimSpace(p.Slot) == "" {
		return errors.New("empty Teams token slot")
	}
	store, err := openTokens(p.Database)
	if err != nil {
		return err
	}
	defer store.db.Close()
	_, err = store.db.Exec(tokenPut, tokenArgs(p.Slot, t)...)
	return err
}

// RemoveTokenCache removes one credential, never a database containing other
// identities. The caller keeps the refresh flock across this operation.
func RemoveTokenCache(ctx context.Context, p TokenLocation) error {
	unlock, err := lockFile(ctx, p.lockPath())
	if err != nil {
		return err
	}
	defer unlock()
	db, err := sqlitestate.OpenExisting(p.Database)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = checkTokenVersion(db); err != nil {
		return err
	}
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	tok, err := readTokenInTx(tx, p.Slot)
	if err != nil {
		return err
	}
	if tok.AccessToken == "" && tok.RefreshToken == "" {
		return errors.New("record is not a Teams token; not removed")
	}
	if _, err = tx.Exec(`DELETE FROM tokens WHERE slot=?`, p.Slot); err != nil {
		return err
	}
	return tx.Commit()
}
func readTokenInTx(tx *sql.Tx, slot string) (TokenCache, error) {
	var t TokenCache
	err := tx.QueryRow(`SELECT `+tokenCols+` FROM tokens WHERE slot=?`, slot).Scan(&t.AccessToken, &t.RefreshToken, &t.ExpiresAt, &t.ExpiresIn, &t.Scope, &t.TokenType)
	if errors.Is(err, sql.ErrNoRows) {
		err = os.ErrNotExist
	}
	return t, err
}
func (p TokenLocation) lockPath() string { return p.Database + "." + safePathPart(p.Slot) + ".lock" }

func resolveTokenOverride(path, slot string) (TokenLocation, error) {
	path, err := filepath.Abs(authDatabasePath(expandHome(path)))
	if err != nil {
		return TokenLocation{}, err
	}
	return resolveTokenLocation(path, slot)
}

func resolveProfileToken(profile, slot string) (TokenLocation, error) {
	root, err := teamsStateDir()
	if err != nil {
		return TokenLocation{}, err
	}
	return resolveTokenLocation(filepath.Join(root, "teams", "profiles", safePathPart(profile), "teams-tokens.sqlite"), slot)
}

func resolveTokenLocation(path, slot string) (TokenLocation, error) {
	p := TokenLocation{Database: path, Slot: slot}
	st, err := openTokens(path)
	if err != nil {
		return p, err
	}
	return p, st.db.Close()
}

func teamsStateDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("PIH_STATE_DIR")); override != "" {
		return filepath.Clean(expandHome(override)), nil
	}
	if base := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); base != "" {
		return filepath.Join(expandHome(base), "pih"), nil
	}
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("get user home dir: %w", err)
		}
		return filepath.Join(home, ".local", "state", "pih"), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("get user config dir: %w", err)
	}
	return filepath.Join(base, "pih", "state"), nil
}

const (
	authProfileDDL = `CREATE TABLE auth_profiles(profile TEXT PRIMARY KEY,tenant_id TEXT NOT NULL,read_client_id TEXT NOT NULL,read_scopes TEXT NOT NULL,full_client_id TEXT NOT NULL,full_scopes TEXT NOT NULL,chat_write_client_id TEXT NOT NULL,chat_write_scopes TEXT NOT NULL)`
	tokenDDL       = `CREATE TABLE tokens(slot TEXT PRIMARY KEY CHECK(slot<>''),access_token TEXT NOT NULL,refresh_token TEXT NOT NULL,expires_at INTEGER NOT NULL,expires_in INTEGER NOT NULL,scope TEXT NOT NULL,token_type TEXT NOT NULL)`
)

func initAuthSchema(db *sql.DB, ddl string) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version == 1 {
		return sqlitestate.Seal(db)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		if _, err = tx.Exec(ddl); err != nil {
			return err
		}
		if _, err = tx.Exec(`PRAGMA user_version=1`); err != nil {
			return err
		}
	case 1:
	default:
		return fmt.Errorf("unsupported Teams auth database version %d", version)
	}
	return sqlitestate.CommitSchema(tx, db)
}
