package perf

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const (
	lineChunk        = 1 << 20
	lineSteps        = session.MaxLine/lineChunk + 1
	boundedReadProof = 4096 // includes header/tail proofs and one /proc counter read
)

func TestChunkedSessionLine(t *testing.T) {
	longTest(t)
	bench := buildBench(t)
	root := filepath.Join(t.TempDir(), "line")
	run(t, exec.CommandContext(t.Context(), bench, "init-line", "-out", root))
	files, err := filepath.Glob(filepath.Join(root, "sessions", "*", "*.jsonl"))
	check(t, err)
	if len(files) != 2 {
		t.Fatalf("L-LINE has %d files", len(files))
	}
	cases := []lineCase{openLine(t, files[0]), openLine(t, files[1])}
	for step := range lineSteps {
		out, err := exec.CommandContext(t.Context(), bench, "append-line", "-out", root).Output()
		check(t, err)
		if string(out) != fmt.Sprintf("complete=%t\n", step == lineSteps-1) {
			t.Fatalf("L-LINE step %d: %s", step, out)
		}
		for i := range cases {
			cases[i].read(t, step, i)
		}
	}
	for _, c := range cases {
		t.Logf("%s: %d read bytes for %d session bytes", filepath.Base(c.path), c.readBytes, c.offset)
	}
}

type lineCase struct {
	path      string
	reader    *session.Reader
	start     session.Checkpoint
	offset    int64
	readBytes uint64
}

func openLine(t *testing.T, path string) lineCase {
	t.Helper()
	reader, err := session.Open(path)
	check(t, err)
	got, cp, err := reader.Next(t.Context(), lineChunk)
	check(t, err)
	if len(got) != 0 || cp.Line != 1 || reader.SessionID().HeaderID == "" {
		t.Fatalf("L-LINE missing session header: %+v", cp)
	}
	return lineCase{path: path, reader: reader, start: cp, offset: cp.Offset, readBytes: uint64(cp.Offset)}
}

func (c *lineCase) read(t *testing.T, step, index int) {
	t.Helper()
	info, err := os.Stat(c.path)
	check(t, err)
	before := procCounter(t, "rchar")
	entries, cp, err := c.reader.Next(t.Context(), lineChunk)
	check(t, err)
	read := procCounter(t, "rchar") - before
	delta := uint64(info.Size() - c.offset)
	if read < delta || read > delta+boundedReadProof {
		t.Errorf("line %d step %d: read %d bytes for %d new bytes", index, step, read, delta)
	}
	c.offset, c.readBytes = info.Size(), c.readBytes+read
	if step != lineSteps-1 {
		if len(entries) != 0 || cp != c.start {
			t.Fatalf("line %d step %d published an incomplete entry", index, step)
		}
		return
	}
	oversize := index == 1
	if len(entries) != 1 || entries[0].ID != "00000001" || entries[0].ParentID != "" ||
		entries[0].Oversize != oversize || cp.Line != 2 || cp.Offset != info.Size() {
		t.Fatalf("line %d: %d entries at checkpoint %+v", index, len(entries), cp)
	}
	again, next, err := c.reader.Next(t.Context(), lineChunk)
	check(t, err)
	if len(again) != 0 || cp != next {
		t.Fatalf("line %d: duplicate entry after EOF", index)
	}
}

func procCounter(t *testing.T, counter string) uint64 {
	t.Helper()
	raw, err := os.ReadFile("/proc/self/io")
	check(t, err)
	for _, row := range strings.Split(string(raw), "\n") {
		name, value, ok := strings.Cut(row, ": ")
		if ok && name == counter {
			n, err := strconv.ParseUint(value, 10, 64)
			check(t, err)
			return n
		}
	}
	t.Fatal(fmt.Errorf("missing /proc/self/io counter %q", counter))
	return 0
}
