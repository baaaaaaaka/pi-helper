package teams

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/channel/teams/sqlitestate"
)

func TestAuthSQLiteFutureCorruptAndMissingFailClosed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tokens.sqlite")
	if _, err := ReadTokenCache(TokenLocation{Database: path, Slot: "full"}); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("read created missing database")
	}
	if err := WriteTokenCache(TokenLocation{Database: path, Slot: "full"}, TokenCache{RefreshToken: "keep"}); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitestate.OpenExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`PRAGMA user_version=99`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err = ReadTokenCache(TokenLocation{Database: path, Slot: "full"}); err == nil {
		t.Fatal("future database accepted")
	}
	if err = WriteTokenCache(TokenLocation{Database: path, Slot: "full"}, TokenCache{}); err == nil {
		t.Fatal("future database overwritten")
	}
	corrupt := filepath.Join(dir, "corrupt.sqlite")
	if err = os.WriteFile(corrupt, []byte("broken database"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = openExistingTokens(corrupt); err == nil {
		t.Fatal("corrupt database accepted")
	}
}

func TestAuthSQLiteNativeRowsQuietAndIsolated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.sqlite")
	full := TokenLocation{Database: path, Slot: "full"}
	read := TokenLocation{Database: path, Slot: "read"}
	token := TokenCache{RefreshToken: "full", ExpiresAt: 9007199254740993}
	if err := WriteTokenCache(full, token); err != nil {
		t.Fatal(err)
	}
	if err := WriteTokenCache(read, TokenCache{RefreshToken: "read"}); err != nil {
		t.Fatal(err)
	}
	observer, err := sqlitestate.Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	version := func() int {
		t.Helper()
		var n int
		if err := observer.QueryRow(`PRAGMA data_version`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := version()
	for range 20 {
		if err := WriteTokenCache(full, token); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadTokenCache(full); err != nil || got != token {
			t.Fatalf("token round trip = %+v, %v", got, err)
		}
	}
	if version() != before {
		t.Fatal("unchanged credentials wrote")
	}
	if err := RemoveTokenCache(context.Background(), full); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadTokenCache(full); !os.IsNotExist(err) {
		t.Fatalf("deleted slot: %v", err)
	}
	if got, err := ReadTokenCache(read); err != nil || got.RefreshToken != "read" {
		t.Fatalf("read slot affected: %+v, %v", got, err)
	}
}
