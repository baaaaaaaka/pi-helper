package scenarios

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

func TestFirstSetupOffersExistingCxpProxy(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "SETUP-CXP-PROXY", harness.Options{
		Guarantees: []string{"UX:K4"},
		Title:      "interactive first setup offers to reuse the existing cxp SSH profile",
		NoStart:    true,
		Budget:     60 * time.Second,
		Golden:     harness.GoldenOptions{Skip: "pih first-run interoperability"},
	})
	name := "existing-cxp-profile"
	source := seedCxpProxyProfile(s, name)
	before, err := readDocument(source)
	testOK(t, err)
	terminal := s.RunCLIAs(commandLimit, harness.CLIAs{Binary: "/usr/bin/script"},
		"-qec", shellQuote(s.Opts.Binary)+" setup", "/dev/null")
	text := strings.ToLower(terminal.Combined)
	s.Check("first setup offers the existing profile", strings.Contains(text, "reuse") &&
		(strings.Contains(text, name) || strings.Contains(text, "cxp")), "explicit offer to reuse the cxp SSH proxy", terminal.Combined)
	after, err := readDocument(source)
	testOK(t, err)
	s.Check("the existing cxp configuration remains intact after offering reuse", before == after, "same SQLite bytes", source)
}

func seedCxpProxyProfile(s *scenario, name string) string {
	s.T.Helper()
	dir := filepath.Join(s.Env.ConfigDir, "codex-proxy")
	testOK(s.T, os.MkdirAll(dir, 0o700))
	path := filepath.Join(dir, "config.sqlite")
	db, err := sql.Open("sqlite", path)
	testOK(s.T, err)
	_, err = db.Exec(`CREATE TABLE config_header(id INTEGER PRIMARY KEY CHECK(id=1),version INTEGER NOT NULL,min_reader INTEGER NOT NULL,runtime_generation INTEGER NOT NULL,runtime_migration_id TEXT NOT NULL,runtime_migrated_at TEXT NOT NULL,runtime_cleanup_pending INTEGER NOT NULL,proxy_enabled INTEGER,agent_auto_approve_enabled INTEGER,defaults_model TEXT NOT NULL,defaults_effort TEXT NOT NULL,teams_path_mode TEXT NOT NULL,teams_explicit_path TEXT NOT NULL,teams_shell_override TEXT NOT NULL);
CREATE TABLE profiles(position INTEGER NOT NULL,id TEXT NOT NULL PRIMARY KEY,name TEXT NOT NULL,host TEXT NOT NULL,port INTEGER NOT NULL,user TEXT NOT NULL,route_target_host TEXT NOT NULL,route_target_port INTEGER NOT NULL,created_at TEXT NOT NULL);
CREATE TABLE ssh_args(profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,position INTEGER NOT NULL,value TEXT NOT NULL,PRIMARY KEY(profile_id,position));
INSERT INTO config_header VALUES (1,7,7,0,'','',0,1,NULL,'','','','',''); INSERT INTO profiles VALUES (0,?,?,?,?,?,'',0,?);`,
		"fixture", name, "proxy.example.invalid", 22, "nobody", dashboardFixtureTime().Format(time.RFC3339))
	closeErr := db.Close()
	testOK(s.T, err)
	testOK(s.T, closeErr)
	return path
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}
