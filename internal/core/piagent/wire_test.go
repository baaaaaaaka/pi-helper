package piagent

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestProtocolFrameBounds(t *testing.T) {
	for _, size := range []uint32{0, maxFrame + 1} {
		var input bytes.Buffer
		if err := binary.Write(&input, binary.BigEndian, size); err != nil {
			t.Fatal(err)
		}
		if _, err := readFrame(&input); err == nil {
			t.Fatalf("accepted frame size %d", size)
		}
	}
	data, err := encodeFrame(request{Type: "hello", ID: "1", Token: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if n := binary.BigEndian.Uint32(data[:4]); int(n) != len(data)-4 || !strings.Contains(string(data[4:]), "fixture") {
		t.Fatalf("invalid frame %q", data)
	}
}
