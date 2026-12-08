package scenarios

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	_ "modernc.org/sqlite"
)

// cxp entry/entry_test.go
func TestEntryFreshInstall(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "ENTRY-FRESH", harness.Options{
		Guarantees: []string{"entry-point", "UX:附录A/服务与运维"},
		Title:      "`cxp teams run` on a fresh machine: new store, work served, same store after a restart",
		Budget:     120 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	chat, _ := newWorkChat(s, control, "entry")
	token := s.Token("entry")
	answerPrompt(s, chat.ID, "Entry task "+token, token)
	awaitMessage(s, control.ID, "Request: Entry task "+token)
	path := entryStore(s)
	before, err := os.Stat(path)
	testOK(t, err)
	waitOutboxSettled(s, path)

	s.StopSUT()
	s.StartSUT()
	pollAfter(s, chat.ID)
	next := s.Token("again")
	answerPrompt(s, chat.ID, "After the restart "+next, next)
	awaitMessage(s, control.ID, "Request: After the restart "+next)
	after, err := os.Stat(entryStore(s))
	testOK(t, err)
	s.Check("both starts use the same Teams store", os.SameFile(before, after), path, after.Name())
	controls := 0
	for _, c := range s.Graph.Chats() {
		if c.ID == control.ID || strings.EqualFold(c.Topic, control.Topic) {
			controls++
		}
	}
	s.Check("one control chat across the restart", controls == 1, "1", fmt.Sprint(controls))
}

func entryStore(s *scenario) string {
	s.T.Helper()
	dir := filepath.Join(s.Env.Vars["PIH_STATE_DIR"], "teams")
	root, err := os.Open(dir)
	testOK(s.T, err)
	entries, err := root.ReadDir(2)
	closeErr := root.Close()
	testOK(s.T, err)
	testOK(s.T, closeErr)
	if len(entries) != 1 || !entries[0].IsDir() {
		s.T.Fatalf("expected one store domain in %s, got %v", dir, entries)
	}
	return filepath.Join(dir, entries[0].Name(), "core.sqlite")
}

func waitOutboxSettled(s *scenario, path string) {
	s.T.Helper()
	address := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(1000)"}
	db, err := sql.Open("sqlite", address.String())
	testOK(s.T, err)
	defer func() { testOK(s.T, db.Close()) }()
	s.Require("outbox deliveries settled before restart", commandLimit, func() (bool, string) {
		ctx, cancel := context.WithTimeout(s.T.Context(), time.Second)
		defer cancel()
		var pending int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM outbox WHERE state IN ('queued','sending','unknown')`).Scan(&pending); err != nil {
			return false, err.Error()
		}
		return pending == 0, fmt.Sprintf("%d pending deliveries", pending)
	})
}
