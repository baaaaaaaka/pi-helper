package transcript

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func writeLines(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "rollout-x.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadLeavesIncompleteTailAndAlignsMidLine(t *testing.T) {
	p := writeLines(t, "aaa\n", "bbbb\n", "cc")
	f, _ := os.Open(p)
	defer f.Close()
	lines, next, err := Read(f, 0, 0)
	if err != nil || len(lines) != 2 || next != 9 {
		t.Fatalf("lines %d next %d err %v", len(lines), next, err)
	}
	if string(lines[1].Data) != "bbbb" || lines[1].Off != 4 || lines[1].End != 9 {
		t.Fatalf("line %+v", lines[1])
	}
	// Offset 2 is inside "aaa": skip to the next newline.
	lines, next, _ = Read(f, 2, 0)
	if len(lines) != 1 || string(lines[0].Data) != "bbbb" || next != 9 {
		t.Fatalf("aligned read: %d lines next %d", len(lines), next)
	}
	// Offset exactly at a line start is kept.
	lines, _, _ = Read(f, 4, 0)
	if len(lines) != 1 || string(lines[0].Data) != "bbbb" {
		t.Fatalf("boundary read: %+v", lines)
	}
	// Past the end: nothing, offset unchanged.
	lines, next, err = Read(f, 100, 0)
	if len(lines) != 0 || next != 100 || err != nil {
		t.Fatalf("past end: %d %d %v", len(lines), next, err)
	}
}

func TestReadSkipsOversizeLines(t *testing.T) {
	big := strings.Repeat("x", MaxLine+10)
	p := writeLines(t, big+"\n", "ok\n")
	f, _ := os.Open(p)
	defer f.Close()
	lines, next, err := Read(f, 0, 0)
	if err != nil || len(lines) != 2 || !lines[0].Oversize || lines[0].Data != nil || string(lines[1].Data) != "ok" {
		t.Fatalf("lines %d err %v", len(lines), err)
	}
	if next != int64(len(big)+4) {
		t.Fatalf("next %d", next)
	}
}

func TestReadLimitedPreservesRecordsAndCursor(t *testing.T) {
	path := writeLines(t, "skip\n", "first\n", strings.Repeat("x", MaxLine+1)+"\n", "third\n", "incomplete")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const start = 2 // Inside the first line, which must not count.
	want, wantNext, err := Read(f, start, 0)
	if err != nil || len(want) != 3 || !want[1].Oversize {
		t.Fatalf("unlimited read got %d records at %d, err %v", len(want), wantNext, err)
	}
	next := int64(start)
	var got []Line
	for i, limit := range []int{1, 2} {
		lines, after, err := ReadLimited(f, next, 0, limit)
		if err != nil || len(lines) != limit || after != want[len(got)+limit-1].End {
			t.Fatalf("batch %d got %d records, cursor %d, err %v", i, len(lines), after, err)
		}
		got = append(got, lines...)
		next = after
	}
	if !reflect.DeepEqual(got, want) || next != wantNext {
		t.Fatalf("batched records or cursor differ from the unlimited read")
	}
	if lines, after, err := ReadLimited(f, next, 0, 1); err != nil || len(lines) != 0 || after != next {
		t.Fatalf("incomplete tail: got %d records, cursor %d, err %v", len(lines), after, err)
	}
	// The byte budget still finishes a long line even when room remains
	// under the record cap.
	if lines, after, err := ReadLimited(f, want[1].Off, 1, 5); err != nil || len(lines) != 1 || after != want[1].End {
		t.Fatalf("byte cap: got %d records, cursor %d, err %v", len(lines), after, err)
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = out.WriteString("\n")
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("complete tail: write %v, close %v", err, closeErr)
	}
	lines, after, err := ReadLimited(f, next, 0, 1)
	if err != nil || len(lines) != 1 || string(lines[0].Data) != "incomplete" || after != next+int64(len("incomplete\n")) {
		t.Fatalf("completed tail: got %d records, cursor %d, err %v", len(lines), after, err)
	}
}

func TestReadCutsLongRecordsClassifiedFromTheirHead(t *testing.T) {
	ts := "2026-11-04T10:00:00.000Z"
	big := strings.Repeat("x", 2<<20)
	recs := []string{
		`{"timestamp":"` + ts + `","type":"response_item","payload":{"type":"function_call_output","call_id":"c","output":"` + big + `"}}`,
		`{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"exec_command_end","call_id":"c1","turn_id":"t7","aggregated_output":"` + big + `"}}`,
		`{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"item_completed","thread_id":"th","turn_id":"t7","item":{"type":"AgentMessage","text":"` + big + `"}}}`,
		`{"timestamp":"` + ts + `","type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"` + big + `"}]}}`,
		`{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"task_complete","turn_id":"t7","last_agent_message":"` + big + `"}}`,
		`{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"item_completed","turn_id":"t7","item":{"type":"UserMessage","content":"` + big + `","client_id":"cid"}}}`,
		`{"timestamp":"` + ts + `","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"short"}]}}`,
	}
	cut := []bool{true, true, true, true, false, false, false}
	p := writeLines(t, strings.Join(recs, "\n")+"\n")
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	lines, _, err := Read(f, 0, 0)
	if err != nil || len(lines) != len(recs) {
		t.Fatalf("%d lines, %v", len(lines), err)
	}
	for i, l := range lines {
		if l.Cut != cut[i] {
			t.Errorf("record %d: cut %v, want %v", i, l.Cut, cut[i])
		}
		got, want := ParseLine(l), Parse([]byte(recs[i]))
		if got.Kind != want.Kind || got.TurnID != want.TurnID || got.ThreadID != want.ThreadID || !got.Time.Equal(want.Time) ||
			got.ClientID != want.ClientID || got.Text != want.Text {
			t.Errorf("record %d classified %v %q, want %v %q", i, got.Kind, got.TurnID, want.Kind, want.TurnID)
		}
	}

	// Allocation: 8 skipped tool outputs of 2 MB each.
	var b strings.Builder
	for i := 0; i < 8; i++ {
		b.WriteString(recs[i%2])
		b.WriteByte('\n')
	}
	p2 := writeLines(t, b.String())
	f2, err := os.Open(p2)
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	lines, _, err = Read(f2, 0, 0)
	runtime.ReadMemStats(&after)
	if err != nil || len(lines) != 8 {
		t.Fatalf("%d lines, %v", len(lines), err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 2<<20 {
		t.Fatalf("reading 16 MB of skipped records allocated %d KB, want under 2 MB", alloc>>10)
	}
}
