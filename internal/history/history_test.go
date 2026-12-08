package history

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCatalogRecoveryAndIdentity(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	root, cache := filepath.Join(dir, "sessions"), filepath.Join(dir, "cache.sqlite")
	a := writeFixture(t, root, "a", "daily", "", "first", 10)
	b := writeFixture(t, root, "b", "daily", "", "second", 20)
	writeFixture(t, root, "c", "child", a, "forked", 30)
	check(t, os.WriteFile(cache, []byte("corrupt"), 0600))
	var reports []error
	c, err := NewCatalog(Config{Root: root, CachePath: cache, Report: func(e error) { reports = append(reports, e) }})
	check(t, err)
	var fallback []Project
	projects, err := c.Initial(ctx, func(p []Project) { fallback = p })
	check(t, err)
	if len(reports) == 0 || len(fallback) == 0 || len(projects) != 2 {
		t.Fatalf("corruption report, recent page or projects missing: %v %v %v", reports, fallback, projects)
	}
	var foundFork bool
	for _, p := range projects {
		for _, s := range p.Sessions {
			if s.FilePath == a {
				foundFork = len(s.Children) == 1 && s.Children[0].SessionID == "child"
			}
		}
	}
	if !foundFork {
		t.Fatal("fork missing from its parent with a reused session ID")
	}
	var first [2]string
	for i, path := range []string{a, b} {
		first[i], err = ReadSessionPreviewText(ctx, path, 0, 0)
		check(t, err)
	}
	if first[0] == first[1] || !strings.Contains(first[0], "first") {
		t.Fatalf("wrong previews %q", first)
	}
}

func TestBudgetEvictsWithoutRescanning(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "sessions")
	newest := ""
	for i := range 200 {
		newest = writeFixture(t, root, fmt.Sprint(i), "daily", "", strings.Repeat("x", 1200), int64(i))
	}
	setFixtureDirTime(t, root)
	config := Config{Root: root, CachePath: filepath.Join(dir, "cache.sqlite"), Budget: 64 << 10, Report: historyTestReport(t)}
	c, err := NewCatalog(config)
	check(t, err)
	_, err = c.Refresh(t.Context())
	check(t, err)
	st, err := os.Stat(config.CachePath)
	check(t, err)
	if st.Size() > config.Budget {
		t.Fatalf("cache size %d > %d", st.Size(), config.Budget)
	}
	reopened, err := NewCatalog(config)
	check(t, err)
	projects, err := reopened.Refresh(t.Context())
	check(t, err)
	if len(projects) == 0 || len(projects) >= 200 || projects[0].Sessions[0].FilePath != newest || reopened.sweeps != 0 {
		t.Fatalf("retained %d projects, sweeps %d", len(projects), reopened.sweeps)
	}
}

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeFixture(t testing.TB, root, project, id, parent, text string, stamp int64) string {
	t.Helper()
	dir := filepath.Join(root, project)
	path := filepath.Join(dir, id+".jsonl")
	check(t, os.MkdirAll(dir, 0700))
	h, err := json.Marshal(struct {
		Type string `json:"type"`
		header
	}{"session", header{ID: id, Cwd: dir, ParentSession: parent}})
	check(t, err)
	content, err := json.Marshal(text)
	check(t, err)
	record := fmt.Sprintf("%s\n"+`{"type":"message","id":"one","parentId":null,"message":{"role":"user","content":%s}}`+"\n", h, content)
	check(t, os.WriteFile(path, []byte(record), 0600))
	at := historyFixtureTime(stamp)
	check(t, os.Chtimes(path, at, at))
	setFixtureDirTime(t, dir)
	canonical, err := filepath.EvalSymlinks(path)
	check(t, err)
	return canonical
}

func historyFixtureTime(offset int64) time.Time {
	return time.Unix(1_700_000_000+offset, 0)
}

func setFixtureDirTime(t testing.TB, dir string) {
	t.Helper()
	at := historyFixtureTime(0)
	check(t, os.Chtimes(dir, at, at))
}

func historyTestReport(t *testing.T) func(error) {
	return func(err error) { t.Error(err) }
}

func TestCanceledPreview(t *testing.T) {
	path := writeFixture(t, t.TempDir(), "p", "s", "", "hello", 10)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadSessionPreviewText(ctx, path, 0, 0); err != context.Canceled {
		t.Fatalf("preview error = %v", err)
	}
}

func TestPreviewCacheRejectsReplacedHeader(t *testing.T) {
	dir := t.TempDir()
	path := writeFixture(t, dir, "p", "one", "", "original", 10)
	c, err := NewCatalog(Config{Root: dir, CachePath: filepath.Join(t.TempDir(), "cache.sqlite")})
	check(t, err)
	p, err := c.Refresh(t.Context())
	check(t, err)
	id := p[0].Sessions[0].Identity()
	text, err := c.Preview(t.Context(), id, 0)
	check(t, err)
	if !strings.Contains(text, "original") {
		t.Fatalf("preview = %q", text)
	}
	original, err := os.ReadFile(path)
	check(t, err)
	check(t, os.WriteFile(path, []byte(strings.Replace(string(original), "\"id\":\"one\"", "\"id\":\"two\"", 1)), 0600))
	at := historyFixtureTime(10)
	check(t, os.Chtimes(path, at, at))
	if preview, err := c.Preview(t.Context(), id, 0); err == nil || preview != "" {
		t.Fatalf("stale preview = %q, %v", preview, err)
	}
}

func TestPreviewUsesLastPiBranch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "branch.jsonl")
	fixture := []string{
		`{"type":"session","id":"abc"}`,
		`{"type":"message","id":"a","parentId":null,"message":{"role":"user","content":"question"}}`,
		`{"type":"message","id":"b","parentId":"a","message":{"role":"assistant","content":"old branch"}}`,
		`{"type":"message","id":"c","parentId":"a","message":{"role":"assistant","content":"current branch","stopReason":"stop"}}`,
	}
	check(t, os.WriteFile(path, []byte(strings.Join(fixture, "\n")+"\n"), 0600))
	body, err := ReadSessionPreviewText(t.Context(), path, 0, 0)
	check(t, err)
	if !strings.Contains(body, "User:\nquestion") || !strings.Contains(body, "Pi answer:\ncurrent branch") || strings.Contains(body, "old branch") {
		t.Fatalf("preview = %q", body)
	}
}

func TestLoweredBudgetTrimsExistingCacheInPlace(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Root: filepath.Join(dir, "sessions"), CachePath: filepath.Join(dir, "cache.sqlite"), Report: historyTestReport(t)}
	for i := range 200 {
		writeFixture(t, cfg.Root, fmt.Sprint(i), "daily", "", strings.Repeat("x", 1200), int64(i))
	}
	setFixtureDirTime(t, cfg.Root)
	first, err := NewCatalog(cfg)
	check(t, err)
	_, err = first.Refresh(t.Context())
	check(t, err)
	before, err := os.Stat(cfg.CachePath)
	check(t, err)
	cfg.Budget = MinimumBudget
	second, err := NewCatalog(cfg)
	check(t, err)
	_, err = second.Refresh(t.Context())
	check(t, err)
	after, err := os.Stat(cfg.CachePath)
	check(t, err)
	if !os.SameFile(before, after) || before.Size() <= cfg.Budget || after.Size() > cfg.Budget || second.sweeps != 0 {
		t.Fatalf("budget=%d before=%d after=%d sweeps=%d", cfg.Budget, before.Size(), after.Size(), second.sweeps)
	}
}
