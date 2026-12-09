package session

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testHeader = `{"type":"session","version":3,"id":"daily","cwd":"/work"}` + "\n"

type countingReader struct {
	io.ReaderAt
	bytes int64
}

func (r *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, off)
	r.bytes += int64(n)
	return n, err
}

func TestChunked64MiBLineReadsOnlyNewScanBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { checkError(t, f.Close()) })
	writeString(t, f, testHeader)
	reader, err := Open(path)
	checkError(t, err)
	input := &countingReader{ReaderAt: f}
	next := func() ([]Entry, Checkpoint) {
		before, err := statOpen(f)
		checkError(t, err)
		entries, checkpoint, err := reader.next(context.Background(), input, before, maxReadBytes, func() (fileState, error) {
			return statOpen(f)
		})
		checkError(t, err)
		return entries, checkpoint
	}
	_, start := next()
	const prefix = `{"type":"message","id":"large","parentId":null,"message":{"role":"user","content":"`
	const suffix = `"}}`
	const partSize = 256 << 10
	part := strings.Repeat("A", partSize)
	writeString(t, f, prefix)
	for left := MaxLine - len(prefix) - len(suffix); left > 0; left -= min(left, partSize) {
		writeString(t, f, part[:min(left, partSize)])
		if got, cp := next(); len(got) != 0 || cp != start {
			t.Fatalf("partial bytes left %d: %d entries, checkpoint %+v", left, len(got), cp)
		}
	}
	writeString(t, f, suffix+"\n")
	got, cp := next()
	if len(got) != 1 || got[0].ID != "large" || got[0].Oversize || len(got[0].Raw) != MaxLine {
		t.Fatalf("64 MiB record: %d entries, checkpoint %+v", len(got), cp)
	}
	if cp.Offset != start.Offset+MaxLine+1 || cp.Line != start.Line+1 {
		t.Fatalf("wrong checkpoint: %+v", cp)
	}
	if got, again := next(); len(got) != 0 || again != cp {
		t.Fatalf("delivered twice: %d entries, checkpoint %+v", len(got), again)
	}
	t.Logf("read %d bytes for %d session bytes", input.bytes, cp.Offset)
	if overhead := input.bytes - cp.Offset; overhead < 0 || overhead > (MaxLine/partSize+4)*8*proofWindow {
		t.Fatalf("excess reader I/O: %d bytes for %d bytes", input.bytes, cp.Offset)
	}
}

func checkError(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeString(t testing.TB, w io.StringWriter, value string) {
	t.Helper()
	n, err := w.WriteString(value)
	checkError(t, err)
	if n != len(value) {
		t.Fatal(io.ErrShortWrite)
	}
}

func TestOversizeMetadataAndNextEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oversize.jsonl")
	f, err := os.Create(path)
	checkError(t, err)
	writeString(t, f, testHeader+`{"type":"message","id":"big","parentId":null,"message":"`)
	part := strings.Repeat("x", 1<<20)
	for left := MaxLine; left > 0; left -= len(part) {
		writeString(t, f, part)
	}
	writeString(t, f, "\"}\n"+treeEntry("next", "big"))
	checkError(t, f.Close())
	r, err := Open(path)
	checkError(t, err)
	entries, checkpoint := drainTest(t, r, maxReadBytes, MaxLine/(1<<20))
	if len(entries) != 2 || !entries[0].Oversize || entries[0].Raw != nil || entries[0].ID != "big" ||
		entries[0].ParentID != "" || entries[1].ID != "next" || checkpoint.Line != 3 {
		t.Fatalf("oversize recovery: %d entries, checkpoint %+v", len(entries), checkpoint)
	}
}

func TestPiOversizeCustomEntryKeepsParentChain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.jsonl")
	f, err := os.Create(path)
	checkError(t, err)
	writeString(t, f, testHeader+treeEntry("root", "")+`{"type":"custom","customType":"test","data":{"body":"`)
	part := strings.Repeat("x", 1<<20)
	for i := 0; i < MaxLine/len(part); i++ {
		writeString(t, f, part)
	}
	writeString(t, f, `"},"id":"big","parentId":"root","timestamp":"2020-01-01T00:00:00Z"}`+"\n"+treeEntry("leaf", "big"))
	checkError(t, f.Close())
	for _, reader := range []struct {
		name string
		open func() (*Reader, error)
	}{
		{"strict", func() (*Reader, error) { return Open(path) }},
		{"mirror", func() (*Reader, error) { return ResumeMirror(path, Checkpoint{}) }},
	} {
		t.Run(reader.name, func(t *testing.T) {
			r, err := reader.open()
			checkError(t, err)
			got, cp := drainTest(t, r, maxReadBytes, MaxLine/(1<<20))
			if len(got) != 3 || !got[1].Oversize || got[1].ID != "big" ||
				got[1].ParentID != "root" || got[2].ParentID != "big" || cp.Line != 4 {
				t.Fatalf("missing oversize node or parent link: entries=%d, checkpoint=%+v", len(got), cp)
			}
		})
	}
}

func TestMirrorResumesPastMalformedRecordAndWaitsForPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	checkError(t, err)
	t.Cleanup(func() { checkError(t, f.Close()) })
	prefix := testHeader + treeEntry("first", "") + "{bad JSON}\n"
	tail := treeEntry("second", "first")
	writeString(t, f, prefix+tail[:len(tail)-1])

	strict, err := Open(path)
	checkError(t, err)
	if _, _, err := strict.Next(t.Context(), 0); err == nil {
		t.Fatal("strict reader accepted malformed record")
	}
	mirror, err := ResumeMirror(path, Checkpoint{})
	checkError(t, err)
	entries, cp, err := mirror.Next(t.Context(), 0)
	checkError(t, err)
	if len(entries) != 1 || entries[0].ID != "first" || cp.EntryID != "first" ||
		cp.Line != 3 || cp.Offset != int64(len(prefix)) {
		t.Fatalf("mirror returned %d entries at %+v", len(entries), cp)
	}
	mirror, err = ResumeMirror(path, cp)
	checkError(t, err)
	writeString(t, f, "\n")
	entries, cp, err = mirror.Next(t.Context(), 0)
	checkError(t, err)
	if len(entries) != 1 || entries[0].ID != "second" || cp.Line != 4 {
		t.Fatalf("resumed mirror returned %d entries at %+v", len(entries), cp)
	}
}

func TestResumeAcceptsCheckpointPathAlias(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	checkError(t, os.WriteFile(path, []byte(testHeader+treeEntry("first", "")), 0o600))
	r, err := Open(path)
	checkError(t, err)
	_, cp, err := r.Next(t.Context(), 0)
	checkError(t, err)
	cp.Path = dir + string(os.PathSeparator) + "." + string(os.PathSeparator) + filepath.Base(path)
	resumed, err := ResumeMirror(path, cp)
	checkError(t, err)
	entries, next, err := resumed.Next(t.Context(), 0)
	checkError(t, err)
	if len(entries) != 0 || next.Offset != cp.Offset || next.Path != r.SessionID().Path {
		t.Fatalf("resumed checkpoint = %+v, entries = %+v", next, entries)
	}
	other := filepath.Join(dir, "other.jsonl")
	checkError(t, os.WriteFile(other, []byte(testHeader+treeEntry("first", "")), 0o600))
	if _, err := ResumeMirror(other, cp); err == nil {
		t.Fatal("accepted checkpoint for another file with the same header")
	}
}

func TestSnapshotChangeKeepsCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	checkError(t, os.WriteFile(path, []byte(testHeader+treeEntry("first", "")), 0o600))
	r, err := Open(path)
	checkError(t, err)
	f, err := os.Open(path)
	checkError(t, err)
	t.Cleanup(func() { checkError(t, f.Close()) })
	before, err := statOpen(f)
	checkError(t, err)
	entries, cp, err := r.next(context.Background(), f, before, maxReadBytes, func() (fileState, error) {
		after := before
		after.size--
		return after, nil
	})
	if err == nil || len(entries) != 0 || cp != (Checkpoint{}) {
		t.Fatalf("unstable snapshot: %+v %+v %v", entries, cp, err)
	}
	got, _, err := r.Next(context.Background(), maxReadBytes)
	checkError(t, err)
	if len(got) != 1 || got[0].ID != "first" {
		t.Fatalf("retry: %+v", got)
	}
}

func BenchmarkRead64MiBLine(b *testing.B) {
	path := filepath.Join(b.TempDir(), "large.jsonl")
	f, err := os.Create(path)
	checkError(b, err)
	const prefix = `{"type":"message","id":"large","parentId":null,"message":"`
	const suffix = `"}`
	writeString(b, f, testHeader+prefix)
	part := strings.Repeat("x", 1<<20)
	for left := MaxLine - len(prefix) - len(suffix); left > 0; left -= min(left, len(part)) {
		writeString(b, f, part[:min(left, len(part))])
	}
	writeString(b, f, suffix+"\n")
	checkError(b, f.Close())

	b.SetBytes(MaxLine)
	b.ReportAllocs()
	var longest time.Duration
	const maxTicks = MaxLine/defaultReadBytes + 2
	for b.Loop() {
		r, err := Open(path)
		checkError(b, err)
		var entries []Entry
		for i := 0; i < maxTicks && len(entries) == 0; i++ {
			start := time.Now()
			var err error
			entries, _, err = r.Next(context.Background(), 0)
			longest = max(longest, time.Since(start))
			checkError(b, err)
		}
		if len(entries) != 1 || len(entries[0].Raw) != MaxLine {
			b.Fatalf("large read returned %d entries", len(entries))
		}
	}
	b.ReportMetric(float64(longest.Nanoseconds()), "ns/max-tick")
}
