package piagent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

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
	id := ThreadID(session.SessionID{Path: path, HeaderID: "session"})
	got, found, err := (&Adapter{}).Lookup(t.Context(), 1, id, "turn")
	if err != nil || !found || got.Status != engine.StatusCompleted || got.Final != "done" || got.Model != "actual-provider/actual/model" {
		t.Fatalf("final outcome = %+v, found=%v, err=%v", got, found, err)
	}
}
