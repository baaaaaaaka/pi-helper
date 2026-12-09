package pitranscript

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

func TestLookupLeavesOrphanedInputUnconfirmed(t *testing.T) {
	const data = `{"type":"session","id":"session"}
{"type":"message","id":"u1","parentId":null,"message":{"role":"user","content":"lost"}}
{"type":"custom","id":"m1","parentId":"u1","customType":"pih.input","data":{"inputId":"lost","entryId":"u1","source":"teams"}}
{"type":"message","id":"u2","parentId":"m1","message":{"role":"user","content":"later"}}
{"type":"custom","id":"m2","parentId":"u2","customType":"pih.input","data":{"inputId":"later","entryId":"u2","source":"teams"}}
{"type":"message","id":"a","parentId":"m2","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"answer"}]}}
{"type":"custom","id":"done","parentId":"a","customType":"pih.run","data":{"runId":"later","entryId":"a","outcome":"completed"}}
{"type":"message","id":"tail","parentId":"done"
`
	path := filepath.Join(t.TempDir(), "recover.jsonl")
	if err := os.WriteFile(path, []byte(data[:len(data)-1]), 0600); err != nil {
		t.Fatal(err)
	}
	tree, err := ReadTree(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if _, run, found, err := tree.Lookup("lost"); err != nil || !found || run.RunID != "" {
		t.Fatalf("orphaned input = %+v, %v, %v", run, found, err)
	}
	if _, run, found, err := tree.Lookup("later"); err != nil || !found || run.Final.Text != "answer" {
		t.Fatalf("completed input = %+v, %v, %v", run, found, err)
	}
	if leaf, err := tree.ForkPoint(""); err != nil || leaf != "a" {
		t.Fatalf("partial tail changed fork point = %q, %v", leaf, err)
	}
}

func TestDeliveryKeyUsesStablePiEntryID(t *testing.T) {
	o := Output{RecordID: "entry"}
	if got := o.Key("thread", 2); got != "mirror:thread:entry:2" {
		t.Fatalf("key = %q", got)
	}
}

func TestMirrorSkipsInvalidPayloadType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mirror.jsonl")
	const data = `{"type":"session","id":"session"}
{"type":"message","id":"bad","parentId":null,"message":{"role":42}}
{"type":"message","id":"bad-content","parentId":"bad","message":{"role":"user","content":42}}
{"type":"message","id":"good","parentId":"bad-content","message":{"role":"assistant","stopReason":"stop","content":"answer"}}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := session.ResumeMirror(path, session.Checkpoint{})
	if err != nil {
		t.Fatal(err)
	}
	entries, _, err := r.Next(t.Context(), 0)
	if err != nil || len(entries) != 3 {
		t.Fatalf("mirror entries = %d, %v", len(entries), err)
	}
	var output []Output
	for _, e := range entries {
		rows, err := Decode(e)
		if err != nil {
			t.Fatal(err)
		}
		output = append(output, rows...)
	}
	if len(output) != 1 || output[0].Text != "answer" {
		t.Fatalf("mirror output = %+v", output)
	}
	if _, err := Decode(session.Entry{Type: "message", Raw: entries[0].Raw}); err == nil {
		t.Fatal("strict tree reader accepted malformed message")
	}
}
