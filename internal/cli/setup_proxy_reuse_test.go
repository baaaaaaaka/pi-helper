package cli

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// A live cxp config carries cxp's own publication marker; pih must still read it.
func TestReadCxpSSHProfileIgnoresCxpPublicationMarker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.sqlite")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE TABLE profiles(id TEXT, name TEXT, host TEXT, port INTEGER, user TEXT, route_target_host TEXT, route_target_port INTEGER, created_at TEXT, position INTEGER)",
		"CREATE TABLE ssh_args(profile_id TEXT, position INTEGER, value TEXT)",
		"INSERT INTO profiles VALUES('p1','work','bastion',22,'me','',0,'',0)",
		"INSERT INTO ssh_args VALUES('p1',0,'-oBatchMode=yes')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".published", []byte("CXP-SQLITE-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile, err := readCxpSSHProfile(context.Background(), path)
	if err != nil || profile.ID != "p1" || profile.Host != "bastion" || len(profile.SSHArgs) != 1 {
		t.Fatalf("profile = %+v, err = %v", profile, err)
	}
}
