package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigSQLiteMissingPublishedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.sqlite")
	s, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Load(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err = os.Rename(path, path+".lost"); err != nil {
		t.Fatal(err)
	}
	s, err = NewStore(path)
	if err == nil {
		defer s.Close()
		_, err = s.Load()
	}
	if err == nil || os.IsNotExist(err) {
		t.Fatalf("published loss treated as new config: %v", err)
	}
	if _, err := LoadPathReadOnly(path); err == nil || os.IsNotExist(err) {
		t.Fatalf("read-only published loss treated as defaults: %v", err)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("replacement config database created")
	}
}
