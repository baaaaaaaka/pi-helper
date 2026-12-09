package pitranscript

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

func TestMirrorContinuesAfterLongInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mirror.jsonl")
	const header = `{"type":"session","version":3,"id":"mirror"}` + "\n"
	broken := `{"type":"message","id":"bad","parentId":null,"message":"` + strings.Repeat("x", 12<<10) + "\n"
	const next = `{"type":"message","id":"next","parentId":null,"message":{"role":"user","content":"next prompt"}}` + "\n"
	if err := os.WriteFile(path, []byte(header+broken+next), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := session.ResumeMirror(path, session.Checkpoint{})
	if err != nil {
		t.Fatal(err)
	}
	out, cp, err := Read(t.Context(), r, 0)
	if err != nil || len(out) != 1 || out[0].Text != "next prompt" || cp.Line != 3 {
		t.Fatalf("mirror could not reach the next prompt: %v, checkpoint line %d, error %v", out, cp.Line, err)
	}
	strict, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Read(t.Context(), strict, 0); err == nil {
		t.Fatal("strict transcript decode accepted damaged JSON")
	}
}

func TestBranchAndRunEvidence(t *testing.T) {
	tree, err := ReadTree(t.Context(), "testdata/branch.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	input, run, ok, err := tree.Lookup("turn-one")
	if err != nil || !ok || input.Source != "teams" || run.RunID != "turn-one" || run.Final.Text != "First answer" {
		t.Fatalf("lookup = %+v %+v %v", input, run, ok)
	}
	if leaf, err := tree.ForkPoint(""); leaf != "f" || err != nil {
		t.Fatalf("fork point = %q, %v", leaf, err)
	}
	branch, err := tree.Branch("f")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range branch {
		got = append(got, entry.ID)
	}
	if want := []string{"u", "m", "a", "c", "f"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("branch = %v, want %v", got, want)
	}
	checkMirrorOutput(t, tree.Session.Path)
}

func checkMirrorOutput(t *testing.T, path string) {
	t.Helper()
	r, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	outputs, cp, err := Read(t.Context(), r, 0)
	if err != nil || cp.EntryID != "next" {
		t.Fatalf("read through %v: %v", cp, err)
	}
	want := []struct {
		kind OutputKind
		text string
	}{
		{OutputPrompt, "first"}, {OutputInput, ""}, {OutputStatus, "Working"},
		{OutputTool, "read"}, {OutputCompact, CompactText}, {OutputFinal, "First answer"},
		{OutputEnd, ""}, {OutputFinal, "Sibling answer"}, {OutputPrompt, "Unfinished"},
	}
	if len(outputs) != len(want) {
		t.Fatalf("got %d outputs, want %d", len(outputs), len(want))
	}
	for i, output := range outputs {
		if output.Kind != want[i].kind || output.Text != want[i].text {
			t.Fatalf("output %d = %+v, want %+v", i, output, want[i])
		}
	}
	if outputs[1].Input == nil || outputs[1].Input.Source != "teams" ||
		outputs[6].Run == nil || outputs[6].Run.EntryID != "f" {
		t.Fatalf("input and run evidence = %+v %+v", outputs[1], outputs[6])
	}
}

func TestOversizeEntryKeepsTreeAndNextRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.jsonl")
	writeLargeFixture(t, path)
	tree, err := ReadTree(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := tree.Branch("after")
	if err != nil || len(branch) != 2 || !branch[0].Oversize {
		t.Fatalf("branch = %+v, error = %v", branch, err)
	}
	out, err := Decode(branch[1])
	if err != nil || len(out) != 1 || out[0].Text != CompactText {
		t.Fatalf("decode after huge line = %+v, %v", out, err)
	}
}

func writeLargeFixture(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	chunk := strings.Repeat("x", 1<<20)
	for _, text := range []string{
		"{\"type\":\"session\",\"id\":\"big\"}\n",
		"{\"type\":\"message\",\"id\":\"huge\",\"parentId\":null,\"message\":{\"role\":\"toolResult\",\"content\":\"",
	} {
		if _, err := io.WriteString(f, text); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < session.MaxLine/len(chunk); i++ {
		if _, err := io.WriteString(f, chunk); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := io.WriteString(f, "\"}}\n{\"type\":\"compaction\",\"id\":\"after\",\"parentId\":\"huge\"}\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkReadTree(b *testing.B) {
	for b.Loop() {
		if _, err := ReadTree(context.Background(), "testdata/branch.jsonl"); err != nil {
			b.Fatal(err)
		}
	}
}
