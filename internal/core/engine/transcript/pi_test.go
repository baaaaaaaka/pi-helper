package transcript

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPiSessionDiscoveryUsesCanonicalIdentity(t *testing.T) {
	root := t.TempDir()
	for _, project := range []string{"--alpha--", "--beta--"} {
		dir := filepath.Join(root, project)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		writePiFixture(t, filepath.Join(dir, "2026-10-01T09-00-00.000Z_daily.jsonl"))
	}
	if err := os.WriteFile(filepath.Join(root, "rollout-old.jsonl"), []byte("{\"type\":\"session_meta\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	found, err := Walk(root)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, file := range found {
		meta, err := ReadMeta(file.Path)
		if err != nil {
			continue
		}
		if meta.HeaderID != "daily" || meta.Cwd != "/work" {
			t.Fatalf("meta = %+v", meta)
		}
		ids = append(ids, meta.ID)
	}
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("identities = %v", ids)
	}
}

func TestPiDiscoveryCanonicalizesSessionRoot(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "local.jsonl")
	writePiFixture(t, path)
	link := filepath.Join(t.TempDir(), "sessions")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("session root symlinks unavailable: %v", err)
	}
	found, err := Walk(link)
	if err != nil || len(found) != 1 {
		t.Fatalf("walk returned %v, %v", found, err)
	}
	meta, err := ReadMeta(filepath.Join(link, "local.jsonl"))
	if err != nil || found[0].Path != meta.Path {
		t.Fatalf("discovery path %q, metadata %v, %v", found[0].Path, meta, err)
	}
}

func TestPiSelectionWaitsForProvenanceAndRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.jsonl")
	writePiFixture(t, path,
		piUser("teams", "", "teams prompt"),
		piCustom("input1", "teams", "pih.input", `{"source":"teams","entryId":"teams","inputId":"pih-1"}`),
		piAssistant("one", "input1", "stop", "teams answer"),
		piCustom("run1", "one", "pih.run", `{"outcome":"completed","entryId":"one","runId":"pih-1"}`),
		piUser("tui", "run1", "local prompt"),
		piCustom("input2", "tui", "pih.input", `{"source":"tui","entryId":"tui","inputId":"local"}`),
		piAssistant("two", "input2", "stop", "intermediate"),
		piAssistant("three", "two", "length", "local final"),
	)
	for _, tc := range []struct {
		keep int64
		want []string
	}{
		{0, []string{"local prompt", "intermediate", "local final"}},
		{1 << 30, []string{"teams prompt", "teams answer", "local prompt", "intermediate", "local final"}},
	} {
		meta, err := ReadMeta(path)
		if err != nil {
			t.Fatal(err)
		}
		tr := NewTracker(meta.ID, 0, 0, nil)
		tr.KeepTeams(tc.keep)
		before, err := tr.ReadPi(context.Background(), path, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(before, func(o Output) bool { return o.Kind == OutputFinal && o.Text != "teams answer" }) {
			t.Fatalf("final before boundary: %+v", before)
		}
		addPiFixture(t, path, piCustom("run2", "three", "pih.run", `{"outcome":"completed","entryId":"three","runId":"local"}`))
		after, err := tr.ReadPi(context.Background(), path, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, o := range append(before, after...) {
			if o.Text != "" {
				texts = append(texts, o.Text)
			}
			if o.Text == "local final" && o.Kind != OutputFinal {
				t.Fatalf("local final kind = %s", o.Kind)
			}
		}
		if !slices.Equal(texts, tc.want) {
			t.Fatalf("outputs = %v, want %v", texts, tc.want)
		}
		writePiFixture(t, path,
			piUser("teams", "", "teams prompt"),
			piCustom("input1", "teams", "pih.input", `{"source":"teams","entryId":"teams","inputId":"pih-1"}`),
			piAssistant("one", "input1", "stop", "teams answer"),
			piCustom("run1", "one", "pih.run", `{"outcome":"completed","entryId":"one","runId":"pih-1"}`),
			piUser("tui", "run1", "local prompt"),
			piCustom("input2", "tui", "pih.input", `{"source":"tui","entryId":"tui","inputId":"local"}`),
			piAssistant("two", "input2", "stop", "intermediate"),
			piAssistant("three", "two", "length", "local final"),
		)
	}
}

func writePiFixture(t testing.TB, path string, entries ...string) {
	t.Helper()
	header := `{"type":"session","version":3,"id":"daily","timestamp":"2026-10-01T09:00:00Z","cwd":"/work"}`
	if err := os.WriteFile(path, []byte(header+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	addPiFixture(t, path, entries...)
}

func addPiFixture(t testing.TB, path string, entries ...string) {
	t.Helper()
	if len(entries) == 0 {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(strings.Join(entries, "\n") + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func piUser(id, parent, text string) string {
	return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"user","content":"` + text + `"}}`
}

func piAssistant(id, parent, stop, text string) string {
	return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"assistant","stopReason":"` + stop + `","content":[{"type":"text","text":"` + text + `"}]}}`
}

func piCustom(id, parent, kind, data string) string {
	return `{"type":"custom","id":"` + id + `","parentId":"` + parent + `","customType":"` + kind + `","data":` + data + `}`
}

func TestPiCheckpointResumesAfterSettledPrefix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	writePiFixture(t, path, piUser("u1", "", "original prompt"), piAssistant("a1", "u1", "stop", "original answer"))
	meta, err := ReadMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tr := NewTracker(meta.ID, 0, 0, nil)
	out, err := tr.ReadPi(ctx, path, 1<<20)
	if err != nil || len(out) != 2 {
		t.Fatalf("initial read: %+v %v", out, err)
	}
	off, line := tr.Resume()
	proof := tr.PiProof()
	if PiAnchorID(proof) != "a1" {
		t.Fatalf("anchor = %q", PiAnchorID(proof))
	}
	f, err := Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	appendPi := NewTracker(meta.ID, off, line, nil)
	if err := appendPi.SetPiProof(path, f.Device, f.Inode, proof); err != nil {
		t.Fatal(err)
	}
	addPiFixture(t, path, piUser("u2", "a1", "new prompt"), piAssistant("a2", "u2", "stop", "new answer"))
	out, err = appendPi.ReadPi(ctx, path, 1<<20)
	if err != nil || len(out) != 2 || out[0].RecordID != "u2" || out[1].RecordID != "a2" {
		t.Fatalf("resumed read: %+v %v", out, err)
	}
}

func BenchmarkPiNativeHistory(b *testing.B) {
	path := filepath.Join(b.TempDir(), "session.jsonl")
	records := make([]string, 0, 200)
	parent := ""
	for i := 0; i < 100; i++ {
		user, assistant := fmt.Sprintf("u%d", i), fmt.Sprintf("a%d", i)
		records = append(records, piUser(user, parent, "local prompt"), piAssistant(assistant, user, "stop", "local answer"))
		parent = assistant
	}
	writePiFixture(b, path, records...)
	meta, err := ReadMeta(path)
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		tr := NewTracker(meta.ID, 0, 0, nil)
		if out, err := tr.ReadPi(ctx, path, 1<<20); err != nil || len(out) != 200 {
			b.Fatalf("native history: %d %v", len(out), err)
		}
	}
}

func TestPiCheckpointAdvancesPastAnEmittedNativePrompt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "native.jsonl")
	writePiFixture(t, path, piUser("one", "", "first"))
	info, err := Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := ReadMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	tracker := NewTracker(meta.ID, 0, 0, nil)
	if out, err := tracker.ReadPi(t.Context(), path, 1<<20); err != nil || len(out) != 0 {
		t.Fatalf("prompt was emitted before provenance was known: %v, %v", out, err)
	}
	addPiFixture(t, path, piUser("two", "one", "second"))
	out, err := tracker.ReadPi(t.Context(), path, 1<<20)
	if err != nil || len(out) != 1 || out[0].RecordID != "one" {
		t.Fatalf("first prompt output = %v, %v", out, err)
	}
	off, line := tracker.Resume()
	if off != info.Size || line != 2 {
		t.Fatalf("cursor = %d/%d, want %d/2", off, line, info.Size)
	}
	resumed := NewTracker(meta.ID, off, line, nil)
	if err := resumed.SetPiProof(path, info.Device, info.Inode, tracker.PiProof()); err != nil {
		t.Fatal(err)
	}
	addPiFixture(t, path, piUser("three", "two", "third"))
	out, err = resumed.ReadPi(t.Context(), path, 1<<20)
	if err != nil || len(out) != 1 || out[0].RecordID != "two" {
		t.Fatalf("resume did not emit only the next prompt: %v, %v", out, err)
	}
}

func TestPiScheduledInputKeepsNativeFinal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scheduled.jsonl")
	writePiFixture(t, path,
		piUser("first", "", "regular prompt"),
		piCustom("bad", "first", "pih.input", `{"source":"scheduled","entryId":"other","inputId":"bad"}`),
		piAssistant("one", "bad", "stop", "regular answer"),
		piUser("second", "one", "scheduled prompt"),
		piCustom("schedule", "second", "pih.input", `{"source":"scheduled","entryId":"second","inputId":"cron"}`),
		piAssistant("two", "schedule", "stop", "scheduled answer"),
	)
	meta, err := ReadMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTracker(meta.ID, 0, 0, nil)
	out, err := tr.ReadPi(t.Context(), path, 1<<20)
	if err != nil || len(out) != 4 {
		t.Fatalf("outputs = %+v, %v", out, err)
	}
	if out[0].Kind != OutputPrompt || out[0].Schedule != nil || out[2].Kind != OutputPrompt || out[2].Schedule == nil {
		t.Fatalf("regular and scheduled prompt provenance = %+v, %+v", out[0], out[2])
	}
	if final := out[3]; final.Text != "scheduled answer" || final.Kind != OutputFinal || final.Schedule != nil {
		t.Fatalf("scheduled final = %+v", final)
	}
}
