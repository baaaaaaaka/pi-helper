package skills

import (
	"io"
	"strings"
	"testing"
)

func TestGitOutputLimitAppliesToStreamCopies(t *testing.T) {
	output := &gitOutput{maxBytes: 4}
	source := io.LimitReader(strings.NewReader("0123456789"), 10)
	if count, err := io.Copy(output, source); err == nil || count != 4 || output.buf.String() != "0123" || !output.overflow {
		t.Fatalf("copy = %d, %v; buffered %q, overflow %v", count, err, output.buf.String(), output.overflow)
	}
}
