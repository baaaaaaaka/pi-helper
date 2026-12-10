package cli

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestProcessIdentityPrintsBootAndStartLines(t *testing.T) {
	cmd := newProcessIdentityCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{strconv.Itoa(os.Getpid())})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 || lines[1] == "missing" {
		t.Fatalf("output = %q", out.String())
	}
}

func TestProcessIdentityReportsMissingProcess(t *testing.T) {
	cmd := newProcessIdentityCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"2147483646"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); lines[len(lines)-1] != "missing" {
		t.Fatalf("output = %q", out.String())
	}
}
