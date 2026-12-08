package session_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const header = `{"type":"session","version":3,"id":"local","cwd":"/work"}` + "\n"

func TestResumeAfterSameInodeRewrite(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	writeSession(t, path, `{"type":"message","id":"original","parentId":null}`,
		`{"type":"message","id":"kept","parentId":"original"}`)
	r, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first, saved, err := r.Next(ctx, 0)
	if err != nil || len(first) != 2 || saved.EntryID != "kept" {
		t.Fatalf("first read: %d entries, checkpoint %+v, error %v", len(first), saved, err)
	}

	writeSession(t, path, `{"type":"message","id":"kept","parentId":null}`,
		`{"type":"message","id":"new","parentId":"kept"}`)
	r, err = session.Resume(path, saved)
	if err != nil {
		t.Fatal(err)
	}
	entries, checkpoint, err := r.Next(ctx, 0)
	if err != nil || len(entries) != 1 || entries[0].ID != "new" || entries[0].ParentID != "kept" {
		t.Fatalf("after resume: %+v, error %v", entries, err)
	}
	if checkpoint.Identity != saved.Identity || checkpoint.Line != 3 ||
		checkpoint.EntryID != "new" || checkpoint.Offset != entries[0].End {
		t.Fatalf("after resume checkpoint: %+v", checkpoint)
	}
}

func TestStableEntryKeysWhenSavedLeafDisappears(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	const root = `{"type":"message","id":"root","parentId":null}`
	writeSession(t, path, root, `{"type":"message","id":"lost","parentId":"root"}`)
	r, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first, saved, err := r.Next(ctx, 0)
	if err != nil || len(first) != 2 {
		t.Fatalf("first read: %+v, error %v", first, err)
	}
	id := r.SessionID()
	writeSession(t, path, root, `{"type":"message","id":"branch","parentId":"root"}`)
	r, err = session.Resume(path, saved)
	if err != nil {
		t.Fatal(err)
	}
	entries, checkpoint, err := r.Next(ctx, 0)
	if err != nil || len(entries) != 2 || r.SessionID() != id {
		t.Fatalf("after leaf loss: %+v, checkpoint %+v, error %v", entries, checkpoint, err)
	}
	if !reflect.DeepEqual(first[0], entries[0]) || entries[1].ID != "branch" || checkpoint.EntryID != "branch" {
		t.Fatalf("after leaf loss: %+v, checkpoint %+v", entries, checkpoint)
	}
}

func writeSession(t *testing.T, path string, entries ...string) {
	t.Helper()
	data := header
	for _, entry := range entries {
		data += entry + "\n"
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}
