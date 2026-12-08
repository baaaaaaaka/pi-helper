package hostframe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestProtocolFrameBounds(t *testing.T) {
	for _, size := range []uint32{0, maxFrame + 1} {
		var input bytes.Buffer
		if err := binary.Write(&input, binary.BigEndian, size); err != nil {
			t.Fatal(err)
		}
		if _, err := Read[map[string]string](&input); err == nil {
			t.Fatalf("accepted frame size %d", size)
		}
	}
	var output bytes.Buffer
	if err := Write(&output, map[string]string{"type": "hello", "id": "1", "token": "fixture"}); err != nil {
		t.Fatal(err)
	}
	data := output.Bytes()
	if n := binary.BigEndian.Uint32(data[:4]); int(n) != len(data)-4 || !strings.Contains(string(data[4:]), "fixture") {
		t.Fatalf("invalid frame %q", data)
	}
}

type shortWriter struct{}

func (shortWriter) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestShortFrameWrite(t *testing.T) {
	if err := Write(shortWriter{}, "hello"); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short frame write = %v", err)
	}
}
