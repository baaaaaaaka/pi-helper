package self_test

import (
	"bufio"
	"fmt"
	"os/exec"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/update/self"
)

func TestUpgradeAndRollbackWhileOldProcessRuns(t *testing.T) {
	s := self.Store{Root: t.TempDir(), GOOS: "linux"}
	source := t.TempDir()
	oldBody := "#!/bin/sh\nprintf 'old\\n'\nread value\nprintf 'old:%s\\n' \"$value\"\n"
	newerBody := "#!/bin/sh\nprintf 'new\\n'\n"
	old, err := s.Install(t.Context(), namedFixture(t, source, "old", oldBody), "v1.0.0", verifyBytes(oldBody))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), old.Path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = stdin.Close()
			_ = cmd.Wait()
		}
	})
	reader := bufio.NewScanner(stdout)
	if !reader.Scan() || reader.Text() != "old" {
		t.Fatalf("old readiness: %q, %v", reader.Text(), reader.Err())
	}
	newer, err := s.Install(t.Context(), namedFixture(t, source, "new", newerBody), "v1.1.0", verifyBytes(newerBody))
	if err != nil {
		t.Fatal(err)
	}
	requireCurrent(t, s, newer)
	if _, err := s.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireCurrent(t, s, old)
	if _, err := fmt.Fprintln(stdin, "still-running"); err != nil {
		t.Fatal(err)
	}
	if !reader.Scan() || reader.Text() != "old:still-running" {
		t.Fatalf("old response: %q, %v", reader.Text(), reader.Err())
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
