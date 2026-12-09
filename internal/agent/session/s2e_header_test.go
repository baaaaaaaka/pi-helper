package session_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

func TestS2EReadSessionWithMalformedPrefix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	prefix := "\n" + strings.Repeat("!", 512) + "\n"
	if err := os.WriteFile(path, []byte(prefix+header), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if entries, cp, err := r.Next(t.Context(), int64(len(prefix))); err != nil || len(entries) != 0 || cp.Offset != 0 {
		t.Fatalf("before header: entries=%v checkpoint=%+v err=%v", entries, cp, err)
	}
	_, cp, err := r.Next(t.Context(), 0)
	if err != nil || cp.Identity.HeaderID != "local" || cp.Line != 3 || cp.Offset != int64(len(prefix+header)) {
		t.Fatalf("after header: checkpoint=%+v err=%v", cp, err)
	}
	r, err = session.Resume(path, cp)
	if err != nil {
		t.Fatal(err)
	}
	const record = `{"type":"message","id":"next","parentId":null}` + "\n"
	if err := os.WriteFile(path, []byte(prefix+header+record), 0600); err != nil {
		t.Fatal(err)
	}
	entries, _, err := r.Next(t.Context(), 0)
	if err != nil || len(entries) != 1 || entries[0].ID != "next" {
		t.Fatalf("after resume: entries=%v err=%v", entries, err)
	}
}

func TestS2EFirstValidEntryMustBeSessionHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	for _, candidate := range []string{`{}`, `{"type":"message","id":"first"}`, `{"type":"session","id":5}`} {
		if err := os.WriteFile(path, []byte("bad\n"+candidate+"\n"+header), 0600); err != nil {
			t.Fatal(err)
		}
		r, err := session.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.Next(t.Context(), 0); err == nil {
			t.Fatalf("accepted parsed non-header %s", candidate)
		}
	}
}
