package transcript

import (
	"bytes"
	"io"
)

const (
	batchBlock = 16 << 10
	batchProof = 64
)

// BatchReader retains the incomplete line between work slices. Its scan
// position is private to the reader. Only complete lines advance the cursor.
type BatchReader struct {
	line       lineBuffer
	start      int64
	align      bool
	head, tail [batchProof]byte
}

func (b *BatchReader) Position(off int64) int64 {
	if b.start == off {
		return b.start + b.line.n
	}
	return off
}

func (b *BatchReader) Verify(f io.ReaderAt, off, size int64) error {
	if b.start != off || b.line.n == 0 {
		return nil
	}
	if size < b.Position(off) {
		*b = BatchReader{}
		return nil
	}
	n := min(b.line.n, batchProof)
	var buf [batchProof]byte
	for _, p := range []struct {
		at   int64
		want []byte
	}{{off, b.head[:n]}, {off + b.line.n - n, b.tail[:n]}} {
		if _, err := f.ReadAt(buf[:n], p.at); err != nil {
			return err
		}
		if !bytes.Equal(buf[:n], p.want) {
			*b = BatchReader{}
			return nil
		}
	}
	return nil
}

// Read consumes at most budget bytes from the snapshot and returns at most
// limit records. The one-byte cursor alignment check is separate.
func (b *BatchReader) Read(f io.ReaderAt, off, size, budget int64, limit int) ([]Line, int64, error) {
	if b.line.n == 0 || off != b.start {
		*b = BatchReader{start: off}
		if off > 0 {
			var prev [1]byte
			if _, err := f.ReadAt(prev[:], off-1); err != nil {
				return nil, off, ignoreEOF(err)
			}
			b.align = prev[0] != '\n'
		}
	}
	var block [batchBlock]byte
	var lines []Line
	end := min(size, b.Position(off)+budget)
	for pos := b.Position(off); pos < end && len(lines) < limit; {
		n, err := f.ReadAt(block[:min(int64(len(block)), end-pos)], pos)
		if err != nil && err != io.EOF {
			return nil, off, err
		}
		if n == 0 {
			break
		}
		pos += int64(b.consume(block[:n], limit, &lines))
	}
	return lines, b.start, nil
}

func (b *BatchReader) consume(block []byte, limit int, lines *[]Line) int {
	for i := 0; i < len(block); {
		end := bytes.IndexByte(block[i:], '\n')
		if end < 0 {
			b.remember(block[i:])
			b.line.add(block[i:], lineFragment)
			return len(block)
		}
		end += i + 1
		b.line.add(block[i:end], lineEnd)
		next := b.start + b.line.n
		if !b.align {
			*lines = append(*lines, Line{Off: b.start, End: next, Data: b.line.data(), Oversize: b.line.over, Cut: b.line.cut})
		}
		b.start, b.line, b.align = next, lineBuffer{}, false
		if len(*lines) == limit {
			return end
		}
		i = end
	}
	return len(block)
}

func (b *BatchReader) remember(data []byte) {
	before := b.line.n
	if before < batchProof {
		copy(b.head[before:], data)
	}
	if len(data) >= batchProof {
		copy(b.tail[:], data[len(data)-batchProof:])
		return
	}
	have := int(min(before, batchProof))
	keep := min(have, batchProof-len(data))
	copy(b.tail[:keep], b.tail[have-keep:have])
	copy(b.tail[keep:], data)
}
