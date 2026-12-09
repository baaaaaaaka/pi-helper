package piagent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

func TestLookupRequiresDurableEndForTerminalOutcome(t *testing.T) {
	const admitted = `{"type":"session","version":3,"id":"session","cwd":"/work"}
{"type":"message","id":"user","parentId":null,"message":{"role":"user","content":[{"type":"text","text":"prompt"}]}}
{"type":"custom","id":"input","parentId":"user","customType":"pih.input","data":{"inputId":"turn","entryId":"user","source":"teams"}}
`
	const assistant = `{"type":"message","id":"assistant","parentId":"input","message":{"role":"assistant","stopReason":"aborted","content":[{"type":"text","text":"partial"}]}}
`
	const aborted = `{"type":"custom","id":"end","parentId":"assistant","customType":"pih.run","data":{"runId":"turn","entryId":"assistant","outcome":"aborted"}}
`
	path := filepath.Join(t.TempDir(), "session.jsonl")
	adapter := New(Config{})
	for _, tc := range []struct {
		name, tail, status string
	}{
		{"killed after delivery", "", engine.StatusInProgress},
		{"killed before boundary", assistant, engine.StatusInProgress},
		{"durable abort", assistant + aborted, engine.StatusInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(admitted+tc.tail), 0600); err != nil {
				t.Fatal(err)
			}
			thread := lookupTestThread(t, path)
			out, found, err := adapter.Lookup(t.Context(), 0, thread, "turn")
			if err != nil || !found || out.Status != tc.status || out.Final != "" {
				t.Fatalf("Lookup = (%+v, %v, %v), want %s with no final", out, found, err, tc.status)
			}
		})
	}
}

func TestLookupReturnsActualFinalModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	const body = `{"type":"session","version":3,"id":"session","timestamp":"2026-12-07T00:00:00Z","cwd":"/work"}
{"type":"message","id":"prompt","parentId":null,"message":{"role":"user","content":"hello"}}
{"type":"custom","customType":"pih.input","id":"input","parentId":"prompt","data":{"inputId":"turn","entryId":"prompt","source":"teams"}}
{"type":"message","id":"final","parentId":"input","message":{"role":"assistant","provider":"actual-provider","model":"actual/model","content":[{"type":"text","text":"done"}],"stopReason":"stop"}}
{"type":"custom","customType":"pih.run","id":"settled","parentId":"final","data":{"runId":"turn","entryId":"final","outcome":"completed"}}
`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	id := lookupTestThread(t, path)
	got, found, err := (&Adapter{}).Lookup(t.Context(), 1, id, "turn")
	if err != nil || !found || got.Status != engine.StatusCompleted || got.Final != "done" || got.Model != "actual-provider/actual/model" {
		t.Fatalf("final outcome = %+v, found=%v, err=%v", got, found, err)
	}
}

func lookupTestThread(t testing.TB, path string) string {
	t.Helper()
	reader, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return ThreadID(session.SessionID{Path: reader.SessionID().Path, HeaderID: "session"})
}

func TestLookupRecentRunAfterSnapshotLimit(t *testing.T) {
	id := largeRunFixture(t)
	out, found, err := (&Adapter{}).Lookup(t.Context(), 1, id, "turn")
	if err != nil || !found || out.Status != engine.StatusCompleted || out.Final != "done" {
		t.Fatalf("Lookup = (%+v, %t, %v)", out, found, err)
	}
}

func BenchmarkLookupRecentRun(b *testing.B) {
	id := largeRunFixture(b)
	adapter := &Adapter{}
	b.ReportAllocs()
	for b.Loop() {
		if _, found, err := adapter.Lookup(b.Context(), 1, id, "turn"); err != nil || !found {
			b.Fatalf("Lookup found=%t err=%v", found, err)
		}
	}
}

func largeRunFixture(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "large.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(`{"type":"session","version":3,"id":"session","cwd":"/work"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	// Only the recent records need real blocks. The test reserves the offset
	// of the old history without writing half a gigabyte of fixture data.
	if _, err := f.Seek(512<<20, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`
{"type":"message","id":"prompt","parentId":"old","message":{"role":"user","content":"hello"}}
{"type":"custom","customType":"pih.input","id":"input","parentId":"prompt","data":{"inputId":"turn","entryId":"prompt","source":"teams"}}
{"type":"message","id":"final","parentId":"input","message":{"role":"assistant","content":"done","stopReason":"stop"}}
{"type":"custom","customType":"pih.run","id":"settled","parentId":"final","data":{"runId":"turn","entryId":"final","outcome":"completed"}}
`); err != nil {
		t.Fatal(err)
	}
	return lookupTestThread(t, path)
}
