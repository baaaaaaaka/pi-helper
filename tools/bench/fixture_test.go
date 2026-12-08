package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexReproducible(t *testing.T) {
	dirs := []string{t.TempDir(), t.TempDir(), t.TempDir()}
	for i, seed := range []uint64{21, 21, 22} {
		if err := generateIndex(dirs[i], rngForSeed(seed), 24, 12); err != nil {
			t.Fatal(err)
		}
	}
	want := fixtureHash(t, dirs[0])
	if got := fixtureHash(t, dirs[1]); got != want {
		t.Fatalf("same seed: %x != %x", got, want)
	}
	if got := fixtureHash(t, dirs[2]); got == want {
		t.Fatal("different seeds produced the same fixture")
	}
	contents, err := os.ReadFile(filepath.Join(dirs[0], "work-chats.jsonl"))
	if err != nil || bytes.Count(contents, []byte{'\n'}) != 12 {
		t.Fatalf("expected 12 work chats: %v", err)
	}
	paths, err := filepath.Glob(filepath.Join(dirs[0], "sessions", "*", "*.jsonl"))
	if err != nil || len(paths) != 24 {
		t.Fatalf("sessions=%d: %v", len(paths), err)
	}
	for _, path := range paths {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if entries := checkChain(t, contents); entries < 1 || entries > 50 {
			t.Fatalf("%s: %d entries", path, entries)
		}
	}
}

func checkChain(t *testing.T, contents []byte) int {
	t.Helper()
	lines := bytes.Split(bytes.TrimSuffix(contents, []byte{'\n'}), []byte{'\n'})
	var header sessionHeader
	if err := json.Unmarshal(lines[0], &header); err != nil || header.Type != "session" || header.Version != 3 {
		t.Fatalf("bad header %+v: %v", header, err)
	}
	var prev *string
	for _, line := range lines[1:] {
		var entry sessionEntry
		if err := json.Unmarshal(line, &entry); err != nil || entry.Type != "message" || !sameID(prev, entry.ParentID) {
			t.Fatalf("invalid chain at %q: %v", entry.ID, err)
		}
		prev = &entry.ID
	}
	return len(lines) - 1
}

func sameID(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func fixtureHash(t *testing.T, root string) [32]byte {
	t.Helper()
	hash := sha256.New()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(hash, filepath.ToSlash(rel)+"\x00"); err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = hash.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return [32]byte(hash.Sum(nil))
}

func TestBigAppendResumesPartialRound(t *testing.T) {
	const size = 2*bigEntryBytes + 371
	dirs := []string{t.TempDir(), t.TempDir()}
	for _, dir := range dirs {
		if err := generateBig(dir, rngForSeed(21), 2, size); err != nil {
			t.Fatal(err)
		}
		if err := appendBig(dir, 2, size, 1); err != nil {
			t.Fatal(err)
		}
	}
	second := filepath.Join(dirs[0], bigSession(1).path())
	if err := os.Truncate(second, size+17); err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		for _, round := range []int{1, 2, 2} {
			if err := appendBig(dir, 2, size, round); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got, want := fixtureHash(t, dirs[0]), fixtureHash(t, dirs[1]); got != want {
		t.Fatalf("resumed fixture: %x != %x", got, want)
	}
	result, err := os.ReadFile(filepath.Join(dirs[0], bigSession(0).path()))
	if err != nil || len(result) != size+2*bigEntryBytes {
		t.Fatalf("unexpected append, size=%d: %v", len(result), err)
	}
	if got := checkChain(t, result); got != 5 {
		t.Fatalf("entry count=%d, want 5", got)
	}
	_, records, _ := bytes.Cut(result, []byte{'\n'})
	first, _, _ := bytes.Cut(records, []byte{'\n'})
	var entry sessionEntry
	if err := json.Unmarshal(first, &entry); err != nil {
		t.Fatal(err)
	}
	if got := len(entry.Message.Content[0].Text); got < 1024 {
		t.Fatalf("expected payload in the message body, got %d bytes", got)
	}
}

func TestLineChunkAppendMatchesCompleteFixture(t *testing.T) {
	const target = 2048
	const chunk = 193
	dirs := []string{t.TempDir(), t.TempDir()}
	for _, dir := range dirs {
		if err := initLines(dir, 21); err != nil {
			t.Fatal(err)
		}
	}
	if err := fillLines(dirs[0], 21, target, chunk); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 12; i++ {
		done, err := appendLines(dirs[1], 21, target, chunk)
		checkLineStep(t, dirs[1], target, chunk*i, done, err)
	}
	if got, want := fixtureHash(t, dirs[1]), fixtureHash(t, dirs[0]); got != want {
		t.Fatalf("chunked fixture: %x != %x", got, want)
	}
}

func checkLineStep(t *testing.T, root string, target, written int, done bool, err error) {
	t.Helper()
	if err != nil || done != (written >= target+5) {
		t.Fatalf("after %d bytes: done=%v, err=%v", written, done, err)
	}
	for i, size := range []int{target, target + 4} {
		b, err := os.ReadFile(filepath.Join(root, lineSession(i, 21).path()))
		if err != nil {
			t.Fatal(err)
		}
		_, entry, ok := bytes.Cut(b, []byte{'\n'})
		if !ok || len(entry) != min(written, size+1) {
			t.Fatalf("entry length=%d, written=%d, target=%d", len(entry), written, size)
		}
		if written < size+1 {
			if bytes.Contains(entry, []byte{'\n'}) {
				t.Fatal("unfinished entry contains a newline")
			}
			continue
		}
		checkImage(t, entry)
	}
}

func checkImage(t *testing.T, line []byte) {
	t.Helper()
	var entry struct {
		Message struct {
			Content []struct {
				Type string
				Data string
			}
		}
	}
	if err := json.Unmarshal(line, &entry); err != nil {
		t.Fatal(err)
	}
	image := entry.Message.Content[0]
	if image.Type != "image" || line[len(line)-1] != '\n' {
		t.Fatal("expected a completed pi image entry")
	}
	if _, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(image.Data))); err != nil {
		t.Fatalf("invalid image: %v", err)
	}
}

func TestGraphReproducible(t *testing.T) {
	dirs := []string{t.TempDir(), t.TempDir(), t.TempDir()}
	for i, seed := range []uint64{21, 21, 22} {
		if err := generateGraph(dirs[i], rngForSeed(seed), 16); err != nil {
			t.Fatal(err)
		}
	}
	got := fixtureHash(t, dirs[0])
	if want := fixtureHash(t, dirs[1]); got != want {
		t.Fatalf("same seed: %x != %x", got, want)
	}
	if got == fixtureHash(t, dirs[2]) {
		t.Fatal("different seeds produced the same fixture")
	}
	r := rngForSeed(21)
	for i := range 16 {
		item := graphInput(r, i)
		if item.Body != strings.Join(item.Parts, "") || (item.Card == nil) == (item.Mention == nil) {
			t.Fatalf("invalid input %d", i)
		}
	}
}

func TestGraphRateLimits(t *testing.T) {
	pending := [graphChats]int{}
	for i := range pending {
		pending[i] = 20
	}
	schedule, err := graphSchedule(pending)
	if err != nil {
		t.Fatal(err)
	}
	if schedule.WriteRequests != 2000 || schedule.WriteAttempts != 2004 ||
		schedule.DrainBudgetMillis != schedule.TheoreticalMillis*6/5 {
		t.Fatalf("unexpected totals: %+v", schedule)
	}
	for i, scope := range []string{"chat", "account", "call", "chat"} {
		fault := schedule.Faults[i]
		if fault.Attempt != 500*(i+1) || fault.Scope != scope || fault.RetryAfterSeconds != 10 {
			t.Fatalf("fault %d: %+v", i, fault)
		}
	}
	if got, want := schedule.Faults[2].AtMillis, int64(1500*250+9750); got != want {
		t.Fatalf("account cooldown: got %d ms, want %d", got, want)
	}
}

func TestGraphSingleChatCooldown(t *testing.T) {
	var pending [graphChats]int
	pending[0] = 500
	schedule, err := graphSchedule(pending)
	if err != nil {
		t.Fatal(err)
	}
	if len(schedule.Faults) != 1 || schedule.Faults[0].ChatID != "graph-00" ||
		schedule.Faults[0].AtMillis != 499_250 || schedule.TheoreticalMillis != 509_250 {
		t.Fatalf("unexpected single-chat schedule: %+v", schedule)
	}
}

func TestFixtureCLI(t *testing.T) {
	out := filepath.Join(t.TempDir(), "line")
	if err := run([]string{"init-line", "-out", out}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"append-line", "-out", out}, io.Discard); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		info, err := os.Stat(filepath.Join(out, lineSession(i, defaultSeed).path()))
		if err != nil || info.Size() != int64(len(lineSession(i, defaultSeed).headerLine())+lineChunkBytes) {
			t.Fatalf("chunk %d: %v, %v", i, info, err)
		}
	}
	if err := run([]string{"init-line", "-out", out}, io.Discard); err == nil {
		t.Fatal("expected generation to reject an existing destination")
	}
}

func BenchmarkGraphInput(b *testing.B) {
	rng := rngForSeed(21)
	b.ReportAllocs()
	for i := range b.N {
		graphInput(rng, i%graphBacklog)
	}
}

func BenchmarkBigEntry(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(bigEntryBytes)
	for i := range b.N {
		if _, err := bigEntry(i, bigEntryBytes, "fixed fixture marker"); err != nil {
			b.Fatal(err)
		}
	}
}
