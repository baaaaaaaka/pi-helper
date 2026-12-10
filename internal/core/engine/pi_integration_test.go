package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeLocalPiSession(t *testing.T, root string, at time.Time) {
	t.Helper()
	project := filepath.Join(root, "--work--")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, "2026-10-01T09-00-00.000Z_daily.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for _, rec := range []map[string]any{
		{"type": "session", "version": 3, "id": "daily", "cwd": "/work", "timestamp": at},
		{"type": "message", "id": "user", "parentId": nil, "message": map[string]string{"role": "user", "content": "local prompt"}},
		{"type": "message", "id": "answer", "parentId": "user", "message": map[string]any{"role": "assistant", "stopReason": "stop", "content": []map[string]string{{"type": "text", "text": "local answer"}}}},
	} {
		if err := enc.Encode(rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestPiPublishHistoryCLIRequest(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	r, e := cliRig(t, func(c *Config) { c.SessionsDir = root })
	r.control()
	r.mirrorInitialised()
	writeLocalPiSession(t, root, time.Now().UTC())
	work := r.localChat()
	r.wait("local records mirrored", func() bool { return len(r.own(work, "local answer")) == 1 })
	if link, ok := e.linkByName("daily"); !ok || link.label != "s001" {
		t.Fatalf("local Pi ID did not resolve: %+v", link)
	}
	for _, tc := range []struct {
		id     string
		force  bool
		reply  string
		copies int
	}{
		{"publish-1", false, "Full local Pi history published", 1},
		{"publish-2", false, "already published", 1},
		{"publish-force", true, "Full local Pi history published", 2},
	} {
		res := cliRun(t, e, CLIRequest{ID: tc.id, Op: CLIPublishHistory, Selector: "daily", Force: tc.force})
		if res.Error != "" || !strings.Contains(strings.Join(res.Lines, "\n"), tc.reply) {
			t.Fatalf("%s: %+v", tc.id, res)
		}
		r.wait(tc.id, func() bool { return len(r.own(work, "local answer")) == tc.copies })
	}
}
