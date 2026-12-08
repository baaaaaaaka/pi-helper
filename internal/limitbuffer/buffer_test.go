package limitbuffer

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestCopyEnforcesLimit(t *testing.T) {
	buffer := New(4, "output too large")
	if _, ok := any(buffer).(io.ReaderFrom); ok {
		t.Fatal("buffer exposes ReaderFrom")
	}
	for _, text := range []string{"ab", "cd"} {
		if n, err := io.Copy(buffer, io.LimitReader(strings.NewReader(text), int64(len(text)))); n != 2 || err != nil {
			t.Fatalf("copy = %d, %v", n, err)
		}
	}
	if n, err := io.Copy(buffer, io.LimitReader(strings.NewReader("ef"), 2)); n != 0 || !errors.Is(err, buffer.overflow) {
		t.Fatalf("overflow = %d, %v", n, err)
	}
	if got := buffer.String(); got != "abcd" {
		t.Fatalf("buffer = %q", got)
	}
}
