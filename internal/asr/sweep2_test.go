package asr

import (
	"bytes"
	"testing"
)

func TestBoundedStderrConsumesWholeWrite(t *testing.T) {
	const limit = 16 << 10
	prefix, suffix := bytes.Repeat([]byte("a"), limit), bytes.Repeat([]byte("b"), limit)
	b := &boundedBuffer{max: limit, keepTail: true}
	n, err := b.Write(append(prefix, suffix...))
	if err != nil || n != 2*limit || b.String() != string(suffix) {
		t.Fatalf("Write = %d, %v; retained %d bytes", n, err, len(b.String()))
	}
}
