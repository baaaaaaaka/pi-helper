package history

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

func TestCatalogFindsSessionAfterHeaderCompletes(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	path := writeFixture(t, root, "project", "session-id", "", "hello", 1)
	data, err := os.ReadFile(path)
	check(t, err)
	check(t, os.Truncate(path, 0))
	config := Config{Root: root, CachePath: filepath.Join(t.TempDir(), "cache.sqlite")}
	c, err := NewCatalog(config)
	check(t, err)
	got, err := c.Refresh(t.Context())
	check(t, err)
	if len(got) != 0 {
		t.Fatalf("incomplete header listed as a session: %v", got)
	}
	check(t, os.WriteFile(path, data, 0o600))
	c, err = NewCatalog(config)
	check(t, err)
	got, err = c.Refresh(t.Context())
	check(t, err)
	if len(got) != 1 || got[0].Sessions[0].SessionID != "session-id" {
		t.Fatalf("completed session missing: %v", got)
	}
}

func TestPreviewReadsFullChunkAfterHeader(t *testing.T) {
	path := writeFixture(t, t.TempDir(), "project", "test", "", "hello", 1)
	data, err := os.ReadFile(path)
	check(t, err)
	const lead = `{"type":"message","id":"m","parentId":null,"message":{"role":"user","content":"`
	const tail = "\"}}\n"
	entry := lead + strings.Repeat("x", previewChunk-len(lead)-len(tail)) + tail
	check(t, os.WriteFile(path, append(data[:strings.IndexByte(string(data), '\n')+1], entry...), 0o600))
	got, err := ReadSessionPreviewText(t.Context(), path, 1, 100)
	check(t, err)
	if !strings.Contains(got, "xxxxx") {
		t.Fatalf("complete message missing: %q", got)
	}
}

func TestPreviewReportsEntryLimit(t *testing.T) {
	path := writeFixture(t, t.TempDir(), "project", "test", "", "hello", 1)
	var tail strings.Builder
	for n := range previewEntries {
		fmt.Fprintf(&tail, "{\"type\":\"custom\",\"id\":\"%d\",\"parentId\":\"one\"}\n", n)
	}
	appendHistory(t, path, tail.String())
	if got, err := ReadSessionPreviewText(t.Context(), path, 1, 100); err == nil {
		t.Fatalf("preview silently stopped before latest branch: %q", got)
	}
}

func TestSummaryReadsLatestNameBeyondPrefix(t *testing.T) {
	path := writeFixture(t, t.TempDir(), "project", "test", "", "hello", 1)
	var tail strings.Builder
	tail.WriteString("{\"type\":\"session_info\",\"id\":\"old\",\"parentId\":\"one\",\"name\":\"old title\"}\n")
	for n := 0; tail.Len() < 2*summaryBytes; n++ {
		fmt.Fprintf(&tail, "{\"type\":\"custom\",\"id\":\"%d\",\"parentId\":\"old\"}\n", n)
	}
	tail.WriteString("{\"type\":\"session_info\",\"id\":\"new\",\"parentId\":\"one\",\"name\":\"new title\"}\n")
	appendHistory(t, path, tail.String())
	st, err := os.Stat(path)
	check(t, err)
	got, err := readSummary(t.Context(), path, st)
	check(t, err)
	if got.ThreadName != "new title" || got.FirstPrompt != "hello" {
		t.Fatalf("summary: %+v", got)
	}
}

func appendHistory(t testing.TB, path, data string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	check(t, err)
	_, err = f.WriteString(data)
	check(t, err)
	check(t, f.Close())
}

func TestRecentCacheReaderDoesNotWaitForSQLiteLock(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "sessions")
	writeFixture(t, root, "project", "test", "", "hello", 1)
	c, err := NewCatalog(Config{Root: root, CachePath: filepath.Join(dir, "cache.sqlite")})
	check(t, err)
	_, err = c.Refresh(t.Context())
	check(t, err)
	db, err := c.open("ro")
	check(t, err)
	defer db.Close()
	var delay int
	check(t, db.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&delay))
	if delay != 0 {
		t.Fatalf("cache reader can wait up to %d ms on a SQLite lock", delay)
	}
}

func TestPreviewTracksAppendsAndRewrites(t *testing.T) {
	dir := t.TempDir()
	path := writeFixture(t, dir, "project", "test", "", "hello", 1)
	c, err := NewCatalog(Config{Root: dir, CachePath: filepath.Join(dir, "cache.sqlite")})
	check(t, err)
	id := session.SessionID{Path: path, HeaderID: "test"}
	got, err := c.Preview(t.Context(), id, 1)
	check(t, err)
	if !strings.Contains(got, "hello") {
		t.Fatalf("cold preview: %q", got)
	}
	appendHistory(t, path, previewMessage("second", "one", "appended"))
	got, err = c.Preview(t.Context(), id, 1)
	check(t, err)
	if !strings.Contains(got, "appended") {
		t.Fatalf("appended preview: %q", got)
	}
	data, err := os.ReadFile(path)
	check(t, err)
	rewritten := string(data[:strings.IndexByte(string(data), '\n')+1]) + previewMessage("new", "", "replacement")
	check(t, os.WriteFile(path, []byte(rewritten), 0o600))
	got, err = c.Preview(t.Context(), id, 1)
	check(t, err)
	if !strings.Contains(got, "replacement") {
		t.Fatalf("rewritten preview: %q", got)
	}
}

func BenchmarkPreviewAfterAppend(b *testing.B) {
	path := writeFixture(b, b.TempDir(), "project", "test", "", "hello", 1)
	const recordBytes, records = 1 << 20, 16
	payload := strings.Repeat("x", recordBytes)
	for n := range records {
		appendHistory(b, path, previewMessage(fmt.Sprint(n), "one", payload))
	}
	id := session.SessionID{Path: path, HeaderID: "test"}
	stat, err := os.Stat(path)
	check(b, err)
	seed, err := scanPreview(b.Context(), id, stat, savedPreview{})
	check(b, err)
	appendHistory(b, path, previewMessage("appended", "one", "new message"))
	stat, err = os.Stat(path)
	check(b, err)
	b.Run("full-scan", func(b *testing.B) {
		for b.Loop() {
			_, err := scanPreview(b.Context(), id, stat, savedPreview{})
			check(b, err)
		}
	})
	b.Run("resume", func(b *testing.B) {
		for b.Loop() {
			_, err := scanPreview(b.Context(), id, stat, seed)
			check(b, err)
			delete(seed.tree.nodes, "appended")
		}
	})
}

func previewMessage(id, parent, text string) string {
	return fmt.Sprintf("{\"type\":\"message\",\"id\":%q,\"parentId\":%q,\"message\":{\"role\":\"user\",\"content\":%q}}\n", id, parent, text)
}

func TestSummaryReadsNameBetweenLargeEntries(t *testing.T) {
	path := writeFixture(t, t.TempDir(), "project", "test", "", "hello", 1)
	large := strings.Repeat("x", 2*summaryBytes)
	appendHistory(t, path, fmt.Sprintf(`{"type":"custom","id":"first","parentId":null,"data":%q}`+"\n", large))
	appendHistory(t, path, `{"type":"session_info","id":"rename","parentId":"first","name":"new title"}`+"\n")
	appendHistory(t, path, fmt.Sprintf(`{"type":"custom","id":"second","parentId":"rename","data":%q}`+"\n", large))
	st, err := os.Stat(path)
	check(t, err)
	got, err := readSummary(t.Context(), path, st)
	check(t, err)
	if got.ThreadName != "new title" || got.FirstPrompt != "hello" {
		t.Fatalf("summary: %+v", got)
	}
}

type countedHistoryContext struct {
	context.Context
	checks int
}

func (c *countedHistoryContext) Err() error {
	c.checks++
	return c.Context.Err()
}

func TestSummaryOnlyScansAppendedTitleRange(t *testing.T) {
	root := t.TempDir()
	path := writeFixture(t, root, "project", "test", "", "hello", 1)
	appendHistory(t, path, "{\"type\":\"session_info\",\"id\":\"rename\",\"parentId\":\"one\",\"name\":\"old title\"}\n")
	const blocks = 40
	appendHistory(t, path, previewMessage("bulk", "rename", strings.Repeat("x", blocks*titleScanBlock)))
	c, err := NewCatalog(Config{Root: root, CachePath: filepath.Join(root, "cache.sqlite")})
	check(t, err)
	info, err := os.Stat(path)
	check(t, err)
	rows, err := c.summarizeCandidates(t.Context(), []candidate{{path, info}}, nil)
	check(t, err)
	if len(rows) != 1 || rows[0].ThreadName != "old title" {
		t.Fatalf("initial summary: %+v", rows)
	}
	appendHistory(t, path, previewMessage("appended", "bulk", "more"))
	info, err = os.Stat(path)
	check(t, err)
	ctx := &countedHistoryContext{Context: t.Context()}
	rows, err = c.summarizeCandidates(ctx, []candidate{{path, info}}, map[string]catalogRow{path: rows[0]})
	check(t, err)
	if len(rows) != 1 || rows[0].ThreadName != "old title" || ctx.checks >= blocks/2 {
		t.Fatalf("append rescanned old title range: %d cancellation checks, %+v", ctx.checks, rows)
	}
}

func TestPreviewOnlyScansNewIncompleteBytes(t *testing.T) {
	path := writeFixture(t, t.TempDir(), "project", "test", "", "hello", 1)
	id := session.SessionID{Path: path, HeaderID: "test"}
	const length = 2 << 20
	appendHistory(t, path, `{"type":"message","id":"two","parentId":"one","message":{"role":"user","content":"`+strings.Repeat("x", length))
	st, err := os.Stat(path)
	check(t, err)
	state, err := scanPreview(t.Context(), id, st, savedPreview{})
	check(t, err)
	appendHistory(t, path, "y")
	st, err = os.Stat(path)
	check(t, err)
	ctx := &countedHistoryContext{Context: t.Context()}
	state, err = scanPreview(ctx, id, st, state)
	check(t, err)
	if ctx.checks > 8 {
		t.Fatalf("old incomplete prefix was scanned again: %d cancellation checks", ctx.checks)
	}
	appendHistory(t, path, "z\"}}\n")
	st, err = os.Stat(path)
	check(t, err)
	state, err = scanPreview(t.Context(), id, st, state)
	check(t, err)
	if body := state.tree.nodes["two"].body.Content; !strings.HasSuffix(body, "xyz") {
		t.Fatalf("completed append preview has %d bytes", len(body))
	}
}

func TestPreviewKeepsShortMessagesOnActiveBranch(t *testing.T) {
	path := writeFixture(t, t.TempDir(), "project", "test", "", "first", 1)
	appendHistory(t, path, previewMessage("sibling", "", strings.Repeat("x", PreviewMaxBytes/2+1)))
	appendHistory(t, path, previewMessage("latest", "one", "last"))
	got, err := ReadSessionPreviewText(t.Context(), path, 2, 256)
	check(t, err)
	if !strings.Contains(got, "first") || !strings.Contains(got, "last") {
		t.Fatalf("active branch preview = %q", got)
	}
}

func TestRecentRowsKeepRootAcrossConcurrentScopeChange(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache.sqlite")
	aRoot, bRoot := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	aPath := writeFixture(t, aRoot, "a", "a", "", "a", 1)
	writeFixture(t, bRoot, "b", "b", "", "b", 1)
	a, err := NewCatalog(Config{Root: aRoot, CachePath: cache})
	check(t, err)
	b, err := NewCatalog(Config{Root: bRoot, CachePath: cache})
	check(t, err)
	_, err = a.Refresh(t.Context())
	check(t, err)
	writer, err := a.open("rw")
	check(t, err)
	_, err = writer.ExecContext(t.Context(), "PRAGMA journal_mode=WAL")
	check(t, err)
	check(t, writer.Close())
	db, err := a.open("ro")
	check(t, err)
	defer db.Close()
	snapshot, err := db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	check(t, err)
	defer snapshot.Rollback()
	var root string
	check(t, snapshot.QueryRowContext(t.Context(), "SELECT root FROM meta").Scan(&root))
	_, err = b.Refresh(t.Context())
	check(t, err)
	old, err := recentRows(t.Context(), snapshot, cacheVersion, root, "")
	check(t, err)
	if len(old) != 1 || old[0].Sessions[0].FilePath != aPath {
		t.Fatalf("reader switched roots after concurrent rebuild: %+v", old)
	}
	check(t, snapshot.Rollback())
	changed, err := recentRows(t.Context(), db, cacheVersion, root, "")
	check(t, err)
	if len(changed) != 0 {
		t.Fatalf("query leaked another root's sessions: %+v", changed)
	}
}

func TestRecentReadsVersionOneUntilWriterUpgrades(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "project", "test", "", "hello", 1)
	c, err := NewCatalog(Config{Root: dir, CachePath: filepath.Join(dir, "cache.sqlite")})
	check(t, err)
	_, err = c.Refresh(t.Context())
	check(t, err)
	db, err := c.open("rw")
	check(t, err)
	_, err = db.ExecContext(t.Context(), "ALTER TABLE catalog DROP COLUMN title_proof; PRAGMA user_version=1")
	check(t, err)
	check(t, db.Close())
	got, err := c.Recent(t.Context(), "")
	check(t, err)
	if len(got) != 1 {
		t.Fatalf("version one startup page = %+v", got)
	}
	_, err = c.Refresh(t.Context())
	check(t, err)
	db, err = c.open("ro")
	check(t, err)
	defer db.Close()
	v, err := version(t.Context(), db)
	check(t, err)
	if v != cacheVersion {
		t.Fatalf("cache schema = %d", v)
	}
}

func BenchmarkSummaryAfterAppend(b *testing.B) {
	root := b.TempDir()
	path := writeFixture(b, root, "project", "test", "", "hello", 1)
	appendHistory(b, path, previewMessage("bulk", "one", strings.Repeat("x", 40*titleScanBlock)))
	st, err := os.Stat(path)
	check(b, err)
	old, err := summarizeCandidate(b.Context(), candidate{path, st}, catalogRow{})
	check(b, err)
	appendHistory(b, path, previewMessage("latest", "bulk", "new message"))
	st, err = os.Stat(path)
	check(b, err)
	for _, variant := range []struct {
		name  string
		prior catalogRow
	}{{"full-scan", catalogRow{}}, {"resume", old}} {
		b.Run(variant.name, func(b *testing.B) {
			for b.Loop() {
				_, err := summarizeCandidate(b.Context(), candidate{path, st}, variant.prior)
				check(b, err)
			}
		})
	}
}
