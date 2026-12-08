package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func treeEntry(id, parent string) string {
	parentJSON := "null"
	if parent != "" {
		parentJSON = fmt.Sprintf("%q", parent)
	}
	return fmt.Sprintf("{\"type\":\"message\",\"id\":%q,\"parentId\":%s}\n", id, parentJSON)
}

func drainTest(t testing.TB, r *Reader, budget int64, rounds int) ([]Entry, Checkpoint) {
	t.Helper()
	var out []Entry
	var cp Checkpoint
	for i := 0; i < rounds; i++ {
		got, checkpoint, err := r.Next(context.Background(), budget)
		checkError(t, err)
		out = append(out, got...)
		cp = checkpoint
	}
	return out, cp
}

func requireIDs(t *testing.T, got []Entry, ids ...string) {
	t.Helper()
	var collected []string
	for _, entry := range got {
		collected = append(collected, entry.ID)
	}
	if !reflect.DeepEqual(collected, ids) {
		t.Fatalf("entry IDs %v, want %v", collected, ids)
	}
}

func TestResumeKeepsIncompleteTailAndCompletesOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	first := testHeader + treeEntry("one", "")
	second := treeEntry("two", "one")
	checkError(t, os.WriteFile(path, []byte(first+strings.TrimSuffix(second, "\n")), 0o600))
	reader, err := Open(path)
	checkError(t, err)
	entries, cp := drainTest(t, reader, 9, 20)
	requireIDs(t, entries, "one")
	if cp.Offset != int64(len(first)) || cp.Line != 2 || cp.EntryID != "one" {
		t.Fatalf("checkpoint %+v", cp)
	}
	reader, err = Resume(path, cp)
	checkError(t, err)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	checkError(t, err)
	writeString(t, f, "\n")
	checkError(t, f.Close())
	got, end := drainTest(t, reader, 5, 20)
	requireIDs(t, got, "two")
	if end.Line != 3 || end.Offset != int64(len(first+second)) || !json.Valid(got[0].Raw) {
		t.Fatalf("end %+v, entry %+v", end, got[0])
	}
}

func TestRewriteDetectionAndRealign(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	one, two, leaf := treeEntry("one", ""), treeEntry("two", "one"), treeEntry("old-leaf", "two")
	checkError(t, os.WriteFile(path, []byte(testHeader+one+two+leaf), 0o600))
	r, err := Open(path)
	checkError(t, err)
	got, old := drainTest(t, r, maxReadBytes, 1)
	requireIDs(t, got, "one", "two", "old-leaf")

	// A same-inode rewrite adds entries on both sides of a surviving ID.
	// The old leaf is gone, and the next branch starts from the survivor.
	newBranch := treeEntry("a-new-branch-with-a-long-id", "two")
	inserted := treeEntry("a-new-root", "")
	content := testHeader + one + inserted + two + newBranch
	checkError(t, os.WriteFile(path, []byte(content), 0o600))
	got, rewritten := drainTest(t, r, 17, 30)
	requireIDs(t, got, "a-new-root", "a-new-branch-with-a-long-id")
	if rewritten.Identity != old.Identity || rewritten.Offset != int64(len(content)) ||
		got[1].ParentID != "two" || rewritten.EntryID != got[1].ID {
		t.Fatalf("same-inode rewrite: %+v, branch %+v", rewritten, got[1])
	}

	checkError(t, os.Truncate(path, int64(len(testHeader+one))))
	got, truncated := drainTest(t, r, maxReadBytes, 1)
	requireIDs(t, got)
	if truncated.EntryID != "one" || truncated.Line != 2 {
		t.Fatalf("truncated checkpoint: %+v", truncated)
	}
	got = appendTestEntry(t, r, path, treeEntry("branch", "one"))
	requireIDs(t, got, "branch")

	tmp := filepath.Join(dir, "replacement")
	checkError(t, os.WriteFile(tmp, []byte(testHeader+one+treeEntry("replacement", "one")), 0o600))
	checkError(t, os.Rename(tmp, path))
	got, replaced := drainTest(t, r, maxReadBytes, 1)
	requireIDs(t, got, "replacement")
	if replaced.Identity.Inode == old.Identity.Inode || replaced.Identity.HeaderID != old.Identity.HeaderID {
		t.Fatalf("replacement identity: %+v", replaced.Identity)
	}
}

func appendTestEntry(t *testing.T, r *Reader, path, value string) []Entry {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	checkError(t, err)
	writeString(t, f, value)
	checkError(t, f.Close())
	got, _ := drainTest(t, r, maxReadBytes, 1)
	return got
}

func TestBranchAndSessionIdentity(t *testing.T) {
	dir := t.TempDir()
	first, other := filepath.Join(dir, "first.jsonl"), filepath.Join(dir, "other.jsonl")
	data := []byte(testHeader + treeEntry("root", "") + treeEntry("first-leaf", "root"))
	checkError(t, os.WriteFile(first, data, 0o600))
	checkError(t, os.WriteFile(other, data, 0o600))
	a, err := Open(first)
	checkError(t, err)
	b, err := Open(other)
	checkError(t, err)
	drainTest(t, a, maxReadBytes, 1)
	drainTest(t, b, maxReadBytes, 1)
	if a.SessionID() == b.SessionID() || a.SessionID().HeaderID != b.SessionID().HeaderID {
		t.Fatalf("session keys: %+v and %+v", a.SessionID(), b.SessionID())
	}
	got := appendTestEntry(t, a, first, treeEntry("second-leaf", "root"))
	requireIDs(t, got, "second-leaf")
	canonical, err := filepath.EvalSymlinks(first)
	checkError(t, err)
	if got[0].ParentID != "root" || a.SessionID().Path != canonical {
		t.Fatalf("branch %+v, session %+v", got, a.SessionID())
	}
	checkError(t, os.WriteFile(first, []byte(strings.Replace(testHeader, "daily", "new-session", 1)+treeEntry("root", "")), 0o600))
	got, changed := drainTest(t, a, maxReadBytes, 1)
	requireIDs(t, got, "root")
	if a.SessionID().HeaderID != "new-session" || changed.Identity.HeaderID != "new-session" {
		t.Fatalf("new identity %+v", changed)
	}
}

func TestRewriteChangesEntryHeadBeforeUnchangedTail(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	content := strings.Repeat("x", 4*proofWindow)
	entry := func(id string) string {
		return fmt.Sprintf(`{"type":"message","id":%q,"parentId":null,"content":%q}`, id, content)
	}
	for _, terminator := range []string{"", "\n"} {
		checkError(t, os.WriteFile(path, []byte(testHeader+entry("old")+terminator), 0o600))
		r, err := Open(path)
		checkError(t, err)
		_, _, err = r.Next(ctx, 0)
		checkError(t, err)
		checkError(t, os.WriteFile(path, []byte(testHeader+entry("new")+"\n"+treeEntry("more", "new")), 0o600))
		entries, cp, err := r.Next(ctx, 0)
		checkError(t, err)
		requireIDs(t, entries, "new", "more")
		if cp.Line != 3 || cp.EntryID != "more" {
			t.Fatalf("rewritten checkpoint: %+v", cp)
		}
	}
}
