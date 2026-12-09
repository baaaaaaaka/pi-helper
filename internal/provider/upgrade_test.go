package provider

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
	"github.com/baaaaaaaka/pi-helper/internal/secrets"
)

const upgradeName = "fixture-key"
const upgradeKey = "rc3-test-key"

func TestUpgradeRC3Provider(t *testing.T) {
	dir := t.TempDir()
	p := seedUpgradeProvider(t, dir, "config.sqlite")
	seedUpgradeSQL(t, filepath.Join(dir, "secrets.sqlite"), "secrets.sql")
	original := modelsFile(t, p)
	checkUpgradeKey(t, p)
	checkUpgradeKey(t, p)

	policies, err := p.Policies(t.Context())
	if err != nil || len(policies) != 1 || policies[0].Provider != "fake" ||
		len(policies[0].Origins) != 1 || policies[0].Origins[0] != "https://model.example" {
		t.Fatalf("old approval not preserved: %+v, %v", policies, err)
	}
	if !bytes.Equal(modelsFile(t, p), original) {
		t.Fatal("migration changed models.json")
	}
	changed := bytes.ReplaceAll(original, []byte("model.example"), []byte("other.example"))
	mustUpgrade(t, os.WriteFile(p.modelsPath, changed, 0600))
	var out bytes.Buffer
	if err := p.SecretGet(t.Context(), []string{upgradeName}, &out); !errors.Is(err, ErrOrigin) || out.Len() != 0 {
		t.Fatalf("changed origin got credentials: %v", err)
	}
}

func TestUpgradeRC3SkipsOtherPublicationLocks(t *testing.T) {
	dir := t.TempDir()
	p := seedUpgradeProvider(t, dir, "config.sqlite")
	seedUpgradeSQL(t, filepath.Join(dir, "secrets.sqlite"), "secrets.sql")
	for _, name := range [...]string{"other.pih-provider-lock", "other.models.json.pih-lock"} {
		lock, err := lockPublication(filepath.Join(dir, name))
		mustUpgrade(t, err)
		t.Cleanup(func() { mustUpgrade(t, lock.Close()) })
	}
	checkUpgradeKey(t, p)
}

func TestUpgradeRC3InterruptedSecretPublication(t *testing.T) {
	dir := t.TempDir()
	p := seedUpgradeProvider(t, dir, "config.sqlite")
	seedUpgradeSQL(t, filepath.Join(dir, "secrets.sqlite"), "secrets.sql")
	canonical, err := canonicalPublicationPath(p.configPath)
	mustUpgrade(t, err)
	// The source claim commits before the destination is published.
	_, err = p.keys.ClaimLegacy(t.Context(), upgradeName, canonical)
	mustUpgrade(t, err)
	// SQLite can create the destination file before the first transaction commits.
	empty := filepath.Join(dir, scopedFixtureName(canonical))
	mustUpgrade(t, os.WriteFile(empty, nil, 0600))
	checkUpgradeKey(t, p)
	checkUpgradeKey(t, p)
}

func TestUpgradeRC3AmbiguousLegacySecret(t *testing.T) {
	dir := t.TempDir()
	p := seedUpgradeProvider(t, dir, "config.sqlite")
	// A legacy configuration can use a filename that resembles a lock.
	other := seedUpgradeProvider(t, dir, "other-config.pih-lock")
	seedUpgradeSQL(t, filepath.Join(dir, "secrets.sqlite"), "secrets.sql")
	for _, manager := range []*Manager{p, other} {
		var out bytes.Buffer
		err := manager.SecretGet(t.Context(), []string{upgradeName}, &out)
		if err == nil || !strings.Contains(err.Error(), "multiple configurations") || out.Len() != 0 {
			t.Fatalf("ambiguous source should require recovery: %v", err)
		}
	}
}

func seedUpgradeProvider(t *testing.T, dir, config string) *Manager {
	t.Helper()
	models := filepath.Join(dir, config+".models.json")
	body, err := os.ReadFile("testdata/rc3/models.json")
	mustUpgrade(t, err)
	mustUpgrade(t, os.WriteFile(models, body, 0600))
	path := filepath.Join(dir, config)
	seedUpgradeSQL(t, path, "provider.sql")
	return New(Options{ConfigPath: path, ModelsPath: models, Secrets: secrets.New(filepath.Join(dir, "secrets.sqlite"))})
}

func seedUpgradeSQL(t *testing.T, path, file string) {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("testdata", "rc3", file))
	mustUpgrade(t, err)
	db, err := sqlitestate.Open(path, false)
	mustUpgrade(t, err)
	defer func() { mustUpgrade(t, db.Close()) }()
	_, err = db.ExecContext(t.Context(), string(script))
	mustUpgrade(t, err)
}

func checkUpgradeKey(t *testing.T, p *Manager) {
	t.Helper()
	var out bytes.Buffer
	mustUpgrade(t, p.SecretGet(t.Context(), []string{upgradeName}, &out))
	if out.String() != upgradeKey+"\n" {
		t.Fatal("migration returned the wrong key")
	}
}

func scopedFixtureName(configPath string) string {
	return fmt.Sprintf("secrets.sqlite.%x", sha256.Sum256([]byte(configPath)))
}

func mustUpgrade(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeRC3PendingApproval(t *testing.T) {
	dir := t.TempDir()
	p := seedUpgradeProvider(t, dir, "config.sqlite")
	seedUpgradeSQL(t, filepath.Join(dir, "secrets.sqlite"), "secrets.sql")
	models := modelsFile(t, p)
	mustUpgrade(t, os.Rename(p.modelsPath, p.stagePath()))
	db, err := sqlitestate.Open(p.configPath, false)
	mustUpgrade(t, err)
	mustUpgrade(t, stageRC3Approval(t, db, digest(models)))
	mustUpgrade(t, db.Close())

	other := *p
	other.modelsPath = filepath.Join(dir, "other", "models.json")
	mustUpgrade(t, os.MkdirAll(filepath.Dir(other.modelsPath), 0700))
	if _, err := other.Policies(t.Context()); err == nil || !strings.Contains(err.Error(), "original Pi agent directory") {
		t.Fatalf("recovery from the wrong agent directory: %v", err)
	}
	policies, err := p.Policies(t.Context())
	mustUpgrade(t, err)
	if len(policies) != 1 || policies[0].Provider != "fake" {
		t.Fatalf("approval was not published before launching Pi: %+v", policies)
	}
	checkUpgradeKey(t, p)
}

func stageRC3Approval(t *testing.T, db *sql.DB, after string) error {
	t.Helper()
	_, err := db.ExecContext(t.Context(), "UPDATE pih_provider SET slot=1; UPDATE pih_provider_origin SET slot=1; UPDATE pih_provider_model SET slot=1; UPDATE pih_provider_field SET slot=1;")
	if err != nil {
		return err
	}
	_, err = db.ExecContext(t.Context(), "INSERT INTO pih_provider_publish VALUES(1,'fake','',?)", after)
	return err
}
