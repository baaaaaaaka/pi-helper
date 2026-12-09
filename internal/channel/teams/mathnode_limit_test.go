package teams

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestMathOutputLimitDuringPipeCopy(t *testing.T) {
	const limit = 4 << 10
	out := limitedBuffer{max: limit}
	source := struct{ io.Reader }{strings.NewReader(strings.Repeat("x", 2*limit))}
	if n, err := io.Copy(&out, source); n != 2*limit || err != nil {
		t.Fatalf("copy: %d, %v", n, err)
	}
	if !bytes.Equal(out.Bytes(), bytes.Repeat([]byte("x"), limit)) {
		t.Fatalf("captured %d bytes, want %d", len(out.Bytes()), limit)
	}
}
