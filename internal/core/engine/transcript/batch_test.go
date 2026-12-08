package transcript

import (
	"bytes"
	"io"
	"testing"
)

type countingReaderAt struct {
	io.ReaderAt
	bytes int64
}

func (r *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, off)
	r.bytes += int64(n)
	return n, err
}

func TestBatchReaderLeavesAnIncompleteLineAtItsCheckpoint(t *testing.T) {
	const budget = batchBlock
	line := append([]byte(`{"type":"response_item","payload":{"type":"function_call_output","output":"`), bytes.Repeat([]byte{'A'}, budget*4)...)
	line = append(line, '"', '}', '}')
	stream := &countingReaderAt{ReaderAt: bytes.NewReader(line)}
	var reader BatchReader
	off := int64(0)
	for reader.Position(off) < int64(len(line)) {
		before := stream.bytes
		lines, next, err := reader.Read(stream, off, int64(len(line)), budget, 1)
		if err != nil || len(lines) != 0 || next != off || stream.bytes-before > budget {
			t.Fatalf("incomplete line = %v/%d/%v, read %d bytes", lines, next, err, stream.bytes-before)
		}
	}
	if stream.bytes != int64(len(line)) {
		t.Fatalf("scanned %d bytes for a %d-byte line", stream.bytes, len(line))
	}
	stream.ReaderAt = bytes.NewReader(append(line, '\n'))
	size := int64(len(line) + 1)
	if err := reader.Verify(stream, off, size); err != nil {
		t.Fatal(err)
	}
	lines, next, err := reader.Read(stream, off, size, budget, 1)
	if err != nil || len(lines) != 1 || next != size || !lines[0].Cut {
		t.Fatalf("completed line: %v/%d/%v", lines, next, err)
	}
}

func TestBatchReaderRespectsRecordLimitAndRestartsChangedPrefix(t *testing.T) {
	var reader BatchReader
	a := []byte("partial")
	lines, next, err := reader.Read(bytes.NewReader(a), 0, int64(len(a)), batchBlock, 1)
	if err != nil || len(lines) != 0 || next != 0 {
		t.Fatalf("partial: %v/%d/%v", lines, next, err)
	}
	b := []byte("changed\r\nsecond\n")
	f := bytes.NewReader(b)
	if err := reader.Verify(f, 0, int64(len(b))); err != nil {
		t.Fatal(err)
	}
	lines, next, err = reader.Read(f, 0, int64(len(b)), batchBlock, 1)
	if err != nil || len(lines) != 1 || string(lines[0].Data) != "changed" || next != 9 {
		t.Fatalf("replacement: %v/%d/%v", lines, next, err)
	}
	lines, next, err = reader.Read(f, next, int64(len(b)), batchBlock, 1)
	if err != nil || len(lines) != 1 || string(lines[0].Data) != "second" || next != int64(len(b)) {
		t.Fatalf("remainder: %v/%d/%v", lines, next, err)
	}
}

func BenchmarkMirrorAppendBatch(b *testing.B) {
	record := append(bytes.Repeat([]byte{'x'}, 4095), '\n')
	f := bytes.NewReader(record)
	b.SetBytes(int64(len(record)))
	b.ReportAllocs()
	for range b.N {
		var reader BatchReader
		if lines, _, err := reader.Read(f, 0, int64(len(record)), batchBlock, 32); err != nil || len(lines) != 1 {
			b.Fatal("incomplete record")
		}
	}
}
