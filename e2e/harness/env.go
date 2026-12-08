// Package harness is the Teams black-box E2E harness: the isolated
// environment, the fake model, the scenario lifecycle, waiters, the
// transcript goldens and the global invariants checked at teardown. It
// reaches pih only from outside.
package harness

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	_ "modernc.org/sqlite"
)

// Env is one scenario's isolated filesystem and process environment.
//
// pih reads its configuration from environment variables a user could set
// (HOME, XDG dirs, PI_CODING_AGENT_DIR, token caches, ...). Every one is recorded in
// Vars; the pih processes get exactly Vars (plus PATH and TMPDIR). The test
// process's own environment is never changed, so scenarios run in
// parallel.
type Env struct {
	Root        string
	Home        string
	StateDir    string
	ConfigDir   string
	CacheDir    string
	DataDir     string
	RuntimeDir  string
	PiHome      string
	SessionsDir string
	TokenDir    string
	WorkRoot    string // directory under which scenario work dirs are created

	TokenCaches map[string]string // kind -> path
	Vars        map[string]string // every variable this Env set
	now         func() time.Time
}

// MovedTo is the environment of another machine whose home is home, a
// copy of this one's (the owner's machine move): every path under e.Home
// moves there and the runtime directory is the machine's own. The work
// directories, outside the home, are shared.
func (e *Env) MovedTo(t testing.TB, home string) *Env {
	t.Helper()
	move := func(p string) string {
		rel, err := filepath.Rel(e.Home, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return p
		}
		return filepath.Join(home, rel)
	}
	n := &Env{Root: e.Root, Home: home, StateDir: move(e.StateDir), ConfigDir: move(e.ConfigDir), CacheDir: move(e.CacheDir),
		DataDir: move(e.DataDir), RuntimeDir: home + ".run", PiHome: move(e.PiHome), SessionsDir: move(e.SessionsDir),
		TokenDir: move(e.TokenDir), now: e.now, WorkRoot: e.WorkRoot, TokenCaches: map[string]string{}, Vars: map[string]string{}}
	for k, v := range e.TokenCaches {
		n.TokenCaches[k] = move(v)
	}
	for k, v := range e.Vars {
		n.Vars[k] = move(v)
	}
	n.Vars["XDG_RUNTIME_DIR"] = n.RuntimeDir
	if err := os.MkdirAll(n.RuntimeDir, 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", n.RuntimeDir, err)
	}
	return n
}

// ClientIDs used for the fake app registrations.
const (
	FakeClientID     = "e2e0c11e-0000-4000-8000-000000000001"
	FakeReadClientID = "e2e0c11e-0000-4000-8000-000000000002"
	MachineLabel     = "e2ehost"
)

// Parallel marks the scenario parallel (every SUT is its own process with
// its own environment).
func Parallel(t *testing.T) { t.Parallel() }

// NewEnv creates the directory tree, writes fake token caches issued by g and
// points every relevant environment variable at them.
func NewEnv(t testing.TB, g *fakegraph.Server) *Env {
	t.Helper()
	return newEnv(t, g, time.Now)
}

func newEnv(t testing.TB, g *fakegraph.Server, now func() time.Time) *Env {
	t.Helper()
	root := t.TempDir()
	e := &Env{
		Root:        root,
		now:         now,
		Home:        filepath.Join(root, "home"),
		StateDir:    filepath.Join(root, "home", ".local", "state"),
		ConfigDir:   filepath.Join(root, "home", ".config"),
		CacheDir:    filepath.Join(root, "home", ".cache"),
		DataDir:     filepath.Join(root, "home", ".local", "share"),
		RuntimeDir:  filepath.Join(root, "run"),
		PiHome:      filepath.Join(root, "home", ".pi", "agent"),
		TokenDir:    filepath.Join(root, "home", ".local", "state", "e2e-tokens"),
		WorkRoot:    filepath.Join(root, "work"),
		TokenCaches: map[string]string{},
		Vars:        map[string]string{},
	}
	e.SessionsDir = filepath.Join(e.PiHome, "sessions")
	for _, d := range []string{e.Home, e.StateDir, e.ConfigDir, e.CacheDir, e.DataDir, e.RuntimeDir, e.PiHome, e.SessionsDir, e.WorkRoot} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	if err := os.MkdirAll(e.TokenDir, 0o700); err != nil {
		t.Fatalf("mkdir token dir: %v", err)
	}
	if err := os.Chmod(e.RuntimeDir, 0o700); err != nil {
		t.Fatalf("chmod runtime dir: %v", err)
	}
	scopes := map[string]string{
		"chat":       "openid profile offline_access User.Read Chat.ReadWrite OnlineMeetings.ReadWrite",
		"read":       "openid profile offline_access User.Read Chat.Read Files.Read",
		"file-write": "openid profile offline_access User.Read Chat.ReadWrite Files.ReadWrite",
		"full":       "openid profile offline_access User.Read Chat.ReadWrite OnlineMeetings.ReadWrite Files.ReadWrite",
	}
	for _, kind := range []string{"chat", "read", "file-write", "full"} {
		access, refresh := g.IssueTokens(kind)
		path := filepath.Join(e.TokenDir, "teams-tokens.sqlite")
		writeTokenCache(t, path, kind, access, refresh, scopes[kind], e.now())
		e.TokenCaches[kind] = path
	}

	configureEnv(e)
	return e
}

func configureEnv(e *Env) {
	set := func(k, v string) { e.Vars[k] = v }
	set("HOME", e.Home)
	set("XDG_STATE_HOME", e.StateDir)
	set("XDG_CONFIG_HOME", e.ConfigDir)
	set("XDG_CACHE_HOME", e.CacheDir)
	set("XDG_DATA_HOME", e.DataDir)
	set("XDG_RUNTIME_DIR", e.RuntimeDir)
	set("PI_CODING_AGENT_DIR", e.PiHome)
	set("PIH_STATE_DIR", filepath.Join(e.StateDir, "pih"))
	set("PIH_CONFIG", filepath.Join(e.ConfigDir, "pih", "config.json"))
	set("PIH_TEAMS_AUTH_CONFIG", filepath.Join(e.ConfigDir, "pih", "teams-auth.json"))
	set("PIH_TEAMS_TENANT_ID", fakegraph.TenantID)
	set("PIH_TEAMS_CLIENT_ID", FakeClientID)
	set("PIH_TEAMS_READ_CLIENT_ID", FakeReadClientID)
	set("PIH_TEAMS_FILE_WRITE_CLIENT_ID", FakeClientID)
	set("PIH_TEAMS_FULL_CLIENT_ID", FakeClientID)
	set("PIH_TEAMS_TOKEN_CACHE", e.TokenCaches["chat"])
	set("PIH_TEAMS_READ_TOKEN_CACHE", e.TokenCaches["read"])
	set("PIH_TEAMS_FILE_WRITE_TOKEN_CACHE", e.TokenCaches["file-write"])
	set("PIH_TEAMS_FULL_TOKEN_CACHE", e.TokenCaches["full"])
	set("PIH_TEAMS_PROFILE", "")
	set("PIH_TEAMS_AUTH_PROFILE", "")
	set("PIH_TEAMS_MACHINE_LABEL", MachineLabel)
	set("PIH_TEAMS_MACHINE_ID", "")
	// Service mode: never fall back to interactive device login.
	set("PIH_TEAMS_SERVICE", "1")
	set("PIH_TEAMS_CHILD", "")
	set("PIH_TEAMS_ALLOWED_SHAREPOINT_HOSTS", "")
	// Make any accidental real-network attempt fail fast even outside the
	// offline Docker runner.
	set("HTTPS_PROXY", "http://127.0.0.1:9")
	set("HTTP_PROXY", "http://127.0.0.1:9")
	set("NO_PROXY", "127.0.0.1,localhost")
}

const tokenLifetime = 2 * time.Hour

// Synthetic native fixture, independent of the production migration writer.
func writeTokenCache(t testing.TB, path, slot, access, refresh, scope string, now time.Time) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS tokens(slot TEXT PRIMARY KEY CHECK(slot<>''),access_token TEXT NOT NULL,refresh_token TEXT NOT NULL,expires_at INTEGER NOT NULL,expires_in INTEGER NOT NULL,scope TEXT NOT NULL,token_type TEXT NOT NULL); PRAGMA user_version=1;`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO tokens VALUES(?,?,?,?,?,?,?)`, slot, access, refresh, now.Add(tokenLifetime).Unix(), int64(tokenLifetime/time.Second), scope, "Bearer")
	if err != nil {
		t.Fatal(err)
	}
}
func (e *Env) ExpireToken(t testing.TB, kind string) {
	t.Helper()
	db, err := sql.Open("sqlite", e.TokenCaches[kind])
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`UPDATE tokens SET expires_at=? WHERE slot=?`, e.now().Add(-time.Hour).Unix(), kind); err != nil {
		t.Fatal(err)
	}
}

// WorkDir creates a fresh directory for a Pi session working directory.
func (e *Env) WorkDir(t testing.TB, name string) string {
	t.Helper()
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == ' ' {
			return '-'
		}
		return r
	}, name)
	dir := filepath.Join(e.WorkRoot, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir workdir: %v", err)
	}
	return dir
}

// String summarises the environment for logs.
func (e *Env) String() string {
	return fmt.Sprintf("home=%s pi_home=%s", e.Home, e.PiHome)
}
