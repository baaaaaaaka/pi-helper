package transcript

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestPiUsageExcludesInheritedForkEntries(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "--project--")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(dir, "parent.jsonl")
	child := filepath.Join(dir, "child.jsonl")
	const call = `{"type":"message","id":"call","parentId":null,"message":{"role":"assistant","provider":"test","model":"one","usage":{"input":10,"output":4,"cacheRead":2,"cacheWrite":3,"totalTokens":19,"cost":{"total":0.02}}}}`
	const follow = `{"type":"message","id":"next","parentId":"call","message":{"role":"assistant","provider":"test","model":"one","usage":{"input":3,"output":2,"totalTokens":5}}}`
	write := func(path, header, entries string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(header+"\n"+entries+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(parent, `{"type":"session","version":3,"id":"parent"}`, call)
	write(child, `{"type":"session","version":3,"id":"child","parentSession":`+strconv.Quote(parent)+`}`, call+"\n"+follow)
	meta, err := ReadMeta(parent)
	if err != nil {
		t.Fatal(err)
	}
	got, err := PiUsage(context.Background(), root, [][]string{{meta.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Main) != 1 || len(got[0].Subagents) != 1 {
		t.Fatalf("unexpected sessions: %+v", got)
	}
	main, fork := got[0].Main[0], got[0].Subagents[0]
	if main.Err != nil || fork.Err != nil || fork.Problem != "" {
		t.Fatalf("unexpected usage errors: %+v, %+v", main, fork)
	}
	if got := main.Stats.Overall(); got != (TokenUsage{Input: 15, Cached: 2, CacheWrite: 3, Output: 4, Total: 19}) || main.Stats.Cost != 0.02 {
		t.Fatalf("main usage: %+v, cost %g", got, main.Stats.Cost)
	}
	if got := fork.Stats.Overall().Total; got != 5 {
		t.Fatalf("fork total %d, want 5", got)
	}
}

func BenchmarkPiUsage(b *testing.B) {
	root := b.TempDir()
	dir := filepath.Join(root, "--project--")
	if err := os.Mkdir(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(dir, "history.jsonl")
	f, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	write := func(format string, args ...any) {
		b.Helper()
		if _, err := fmt.Fprintf(f, format+"\n", args...); err != nil {
			b.Fatal(err)
		}
	}
	write(`{"type":"session","version":3,"id":"history"}`)
	const calls = 1000
	for i := range calls {
		parent := "null"
		if i > 0 {
			parent = strconv.Quote(strconv.Itoa(i - 1))
		}
		write(`{"type":"message","id":"%d","parentId":%s,"message":{"role":"assistant","provider":"test","model":"one","usage":{"input":10,"output":4,"cacheRead":2,"cacheWrite":3,"totalTokens":19}}}`, i, parent)
	}
	if err := f.Close(); err != nil {
		b.Fatal(err)
	}
	meta, err := ReadMeta(path)
	if err != nil {
		b.Fatal(err)
	}
	chats := [][]string{{meta.ID}}
	for b.Loop() {
		got, err := PiUsage(context.Background(), root, chats)
		if err != nil {
			b.Fatal(err)
		}
		if main := got[0].Main[0]; main.Err != nil || main.Stats.Overall().Total != calls*19 {
			b.Fatalf("unexpected total: %d, %v", main.Stats.Overall().Total, main.Err)
		}
	}
}
