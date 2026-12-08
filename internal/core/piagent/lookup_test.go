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
	thread := ThreadID(session.SessionID{Path: path, HeaderID: "session"})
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
			out, found, err := adapter.Lookup(t.Context(), 0, thread, "turn")
			if err != nil || !found || out.Status != tc.status || out.Final != "" {
				t.Fatalf("Lookup = (%+v, %v, %v), want %s with no final", out, found, err, tc.status)
			}
		})
	}
}
