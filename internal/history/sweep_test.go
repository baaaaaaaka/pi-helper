package history

import (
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
