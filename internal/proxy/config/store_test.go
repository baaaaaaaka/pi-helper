package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestStore_LoadMissingReturnsDefault(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.sqlite"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Version != CurrentVersion {
		t.Fatalf("Version=%d want %d", cfg.Version, CurrentVersion)
	}
}

func TestStore_SaveAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.sqlite"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	now := time.Now().UTC().Truncate(time.Second)
	in := Config{
		Version: CurrentVersion,
		Profiles: []Profile{
			{ID: "p1", Name: "n1", Host: "h", Port: 22, User: "u", CreatedAt: now},
		},
	}

	if err := store.Save(in); err != nil {
		t.Fatalf("Save: %v", err)
	}

	out, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if out.Version != CurrentVersion {
		t.Fatalf("Version=%d want %d", out.Version, CurrentVersion)
	}
	if len(out.Profiles) != 1 || out.Profiles[0].ID != "p1" {
		t.Fatalf("Profiles=%#v", out.Profiles)
	}
}

func TestStore_LoadAcceptsNewerAdditiveConfig(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "config.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	defer store.Close()
	if err = store.Save(Config{Profiles: []Profile{{ID: "p1"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec(`UPDATE config_header SET version=? WHERE id=1`, CurrentVersion+1); err != nil {
		t.Fatal(err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version != CurrentVersion+1 || len(cfg.Profiles) != 1 {
		t.Fatalf("future additive read %#v", cfg)
	}
	if err = store.Save(cfg); err == nil {
		t.Fatal("older writer overwrote newer config")
	}
}

func TestStore_SaveStampsReaderFloor(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.sqlite")
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Save(Config{}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Version != CurrentVersion {
		t.Fatalf("Version=%d want %d", cfg.Version, CurrentVersion)
	}
	if cfg.MinReader != MinReaderVersion {
		t.Fatalf("MinReader=%d want %d", cfg.MinReader, MinReaderVersion)
	}
}

func TestStoreRejectsUnknownBreakingReaderFloorAfterAdditiveWriterBump(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.sqlite")
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.Save(Config{}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec("UPDATE config_header SET version=?, min_reader=?", CurrentVersion+1, MinReaderVersion+1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err == nil {
		t.Fatal("Load accepted a config with an unsupported breaking reader floor")
	} else {
		var stale *StaleReaderError
		if !errors.As(err, &stale) {
			t.Fatalf("Load error = %T %v, want StaleReaderError", err, err)
		}
		if stale.FileMinReader != MinReaderVersion+1 || stale.Supported != 1 {
			t.Fatalf("stale reader error = %#v", stale)
		}
	}
}

func TestDefaultPathForHome(t *testing.T) {
	if _, err := DefaultPathForHome("  "); err == nil {
		t.Fatal("accepted an empty home directory")
	}
	home := filepath.Join(string(filepath.Separator), "tmp", "test-home")

	got, err := DefaultPathForHome(home)
	if err != nil {
		t.Fatalf("DefaultPathForHome: %v", err)
	}

	want := filepath.Join(home, ".config", "pih", "config.sqlite")
	switch runtime.GOOS {
	case "windows":
		want = filepath.Join(home, "AppData", "Roaming", "pih", "config.sqlite")
	case "darwin":
		want = filepath.Join(home, "Library", "Application Support", "pih", "config.sqlite")
	}
	if got != want {
		t.Fatalf("DefaultPathForHome = %q, want %q", got, want)
	}
}

func TestStore_UpdateIsSerialized(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.sqlite"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	const n = 25
	var wg sync.WaitGroup
	errCh := make(chan error, n)
	wg.Add(n)
	for i := 0; i < n; i++ {
		i := i
		go func() {
			defer wg.Done()
			errCh <- store.Update(func(cfg *Config) error {
				cfg.UpsertProfile(Profile{
					ID:        fmt.Sprintf("p%02d", i),
					Name:      "n",
					Host:      "h",
					Port:      22,
					User:      "u",
					CreatedAt: time.Now(),
				})
				return nil
			})
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
	}

	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Profiles) != n {
		t.Fatalf("Profiles len=%d want %d", len(cfg.Profiles), n)
	}
}

func TestStore_ErrorPaths(t *testing.T) {
	t.Run("Update propagates callback error", func(t *testing.T) {
		dir := t.TempDir()
		store, err := NewStore(filepath.Join(dir, "config.sqlite"))
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		t.Cleanup(func() { store.Close() })
		if err := store.Update(func(cfg *Config) error {
			cfg.Version = CurrentVersion
			return fmt.Errorf("boom")
		}); err == nil {
			t.Fatalf("expected callback error")
		}
	})
}

func TestNewStoreDefaultPath(t *testing.T) {
	dir := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", dir)
	case "darwin":
		t.Setenv("HOME", dir)
	default:
		t.Setenv("XDG_CONFIG_HOME", dir)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("UserConfigDir error: %v", err)
	}
	store, err := NewStore("")
	if err != nil {
		t.Fatalf("NewStore error: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	want := filepath.Join(base, "pih", "config.sqlite")
	if store.Path() != want {
		t.Fatalf("expected path %q, got %q", want, store.Path())
	}
}
