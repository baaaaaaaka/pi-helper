package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestTerminal(t *testing.T) {
	var output bytes.Buffer
	cmd := "test -t 0 && test -t 1 && read -r line && printf 'received=%s\\n' \"$line\""
	if err := run([]string{"sh", "-c", cmd}, strings.NewReader("ping\n"), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "received=ping") {
		t.Fatalf("terminal output %q", output.String())
	}
}
