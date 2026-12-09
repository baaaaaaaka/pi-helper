package scenarios

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
)

func TestS2ENewHostReadsPolicyAddedAfterDaemonStart(t *testing.T) {
	s := newScenario(t, "local", "S2E-PROVIDER-POLICY", harness.Options{
		Title:   "a new Pi host reads an approval added after daemon startup",
		NoStart: true,
		Golden:  harness.GoldenOptions{Skip: "Pi provider policy"},
	})
	marker := filepath.Join(s.Env.Root, "host-policies")
	host := s.Opts.UserEnv["PIH_HOST_ENTRY"]
	wrap := filepath.Join(s.Env.Root, "node", "pih-host", "src", "main.mjs")
	testOK(t, os.MkdirAll(filepath.Dir(wrap), 0o700))
	testOK(t, os.Symlink(filepath.Join(filepath.Dir(host), "..", "..", "pih-control"),
		filepath.Join(s.Env.Root, "node", "pih-control")))
	script := fmt.Sprintf(`import fs from "node:fs";
fs.writeFileSync(%q, process.env.PIH_PROVIDER_POLICIES ?? "[]");
await import(%q);`, marker, host)
	testOK(t, os.WriteFile(wrap, []byte(script), 0o600))
	s.Opts.UserEnv["PIH_HOST_ENTRY"] = wrap
	s.StartSUT()
	readyControlChat(s)
	writeS2EProviderPolicy(s, "fixture", "https://approved.invalid")

	attachTerminal(s, "history-new:"+s.Env.WorkDir(t, "policy"))
	data, err := os.ReadFile(marker)
	testOK(t, err)
	var policies []struct {
		Provider string
		Origins  []string
	}
	testOK(t, json.Unmarshal(data, &policies))
	if len(policies) != 1 || policies[0].Provider != "fixture" || len(policies[0].Origins) != 1 ||
		policies[0].Origins[0] != "https://approved.invalid" {
		t.Fatalf("new host saw startup snapshot: %s", data)
	}
}

func writeS2EProviderPolicy(s *scenario, provider, origin string) {
	t := s.T
	t.Helper()
	path := s.Env.Vars["PIH_CONFIG"]
	cfg, err := config.NewStore(path)
	testOK(t, err)
	_, err = cfg.Load()
	testOK(t, err)
	testOK(t, cfg.Close())
	db, err := sql.Open("sqlite", path)
	testOK(t, err)
	_, err = db.ExecContext(t.Context(), `
		CREATE TABLE pih_provider(provider TEXT, slot INTEGER, version TEXT, source TEXT, secret TEXT,
			digest TEXT, notice TEXT, default_model TEXT, default_level TEXT);
		CREATE TABLE pih_provider_origin(provider TEXT, slot INTEGER, origin TEXT);
		CREATE TABLE pih_provider_model(provider TEXT, slot INTEGER, model TEXT, recommended_rank INTEGER, requires_proxy INTEGER);
		CREATE TABLE pih_provider_schedule(provider TEXT PRIMARY KEY, next_attempt_at INTEGER NOT NULL);`)
	testOK(t, err)
	tx, err := db.BeginTx(t.Context(), nil)
	testOK(t, err)
	_, err = tx.Exec(`INSERT INTO pih_provider VALUES(?, 0, '1', '', '', '', '', 'probe', '')`, provider)
	testOK(t, err)
	_, err = tx.Exec(`INSERT INTO pih_provider_schedule VALUES(?, 253402300799000)`, provider)
	testOK(t, err)
	_, err = tx.Exec(`INSERT INTO pih_provider_origin VALUES(?, 0, ?)`, provider, origin)
	testOK(t, err)
	_, err = tx.Exec(`INSERT INTO pih_provider_model VALUES(?, 0, 'probe', NULL, 0)`, provider)
	testOK(t, err)
	testOK(t, tx.Commit())
	testOK(t, db.Close())
}
