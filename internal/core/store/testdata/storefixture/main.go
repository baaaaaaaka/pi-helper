// Command storefixture regenerates the empty and large SQLite fixtures.
package main

import (
	"compress/gzip"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: storefixture <empty|unknown-history> <path>")
		os.Exit(2)
	}
	if err := generate(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(kind, target string) error {
	dir, err := os.MkdirTemp("", "pih-unknown-history-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "core.sqlite")
	switch kind {
	case "empty":
		return writeEmptyStore(path, target)
	case "unknown-history":
		return writeUnknownHistory(path, target)
	default:
		return fmt.Errorf("unknown store fixture %q", kind)
	}
}

func writeEmptyStore(path, target string) error {
	s, err := store.OpenWith(path, store.Options{Now: fixtureNow})
	if err != nil {
		return err
	}
	if err := s.Close(); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(target, data, 0o600)
}

func writeUnknownHistory(path, target string) error {
	if err := createConversation(path); err != nil {
		return err
	}
	if err := insertHistory(path); err != nil {
		return err
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	zip := gzip.NewWriter(out)
	_, err = io.Copy(zip, in)
	return errors.Join(err, zip.Close(), out.Close())
}

const fixtureTime = 1_800_000_000_000

func fixtureNow() time.Time { return time.UnixMilli(fixtureTime) }

func createConversation(path string) (err error) {
	s, err := store.OpenWith(path, store.Options{Now: fixtureNow})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	if _, err := s.Acquire(store.Ident{Host: "h1", InstallHost: "h1", PID: 100, BootID: "boot-1"}); err != nil {
		return err
	}
	return s.Update(func(tx *store.Tx) error {
		id, err := tx.CreateConversation(store.NewConversation{
			Label: "large-unknown", Kind: store.KindWork, Channel: "teams", ExtChatID: "chat-large-unknown",
		})
		if err != nil {
			return err
		}
		return tx.Bind(store.Thread{ConvID: id, ThreadID: "th-large-unknown", Cwd: "/w", Model: "m1", Effort: "high"})
	})
}

func insertHistory(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	_, err = db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<100000)
 INSERT INTO outbox(conv_id,delivery_key,seq,kind,body,state,created_at)
 SELECT 1, 'unknown:'||x, x, 'progress', 'retained body', 'unknown', ? FROM n`, fixtureTime)
	return errors.Join(err, db.Close())
}
