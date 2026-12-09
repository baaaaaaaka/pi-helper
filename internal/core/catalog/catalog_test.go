package catalog

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The cxp originals come from origin/main at 91d1f01125cd5c866c6cf96c075c16825c2dc90e.
// Each source location is a file, one-based line, and byte column.
type snapshot struct {
	message
	Sources []string `json:"sources"`
	Omit    []int    `json:"omit"`
	Trim    string   `json:"trim"`
	UX      string   `json:"ux"`
}

func TestFrozenCXPText(t *testing.T) {
	c := testCatalog(t)
	files, err := filepath.Glob("testdata/cxp-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	approved := make(map[ID]snapshot)
	readSnapshots(t, "testdata/pih-model-diffs.jsonl", func(s snapshot) {
		switch s.UX {
		case "C1", "C5", "R1", "R3":
		default:
			t.Fatalf("unknown Pi model approval %q for %s", s.UX, s.ID)
		}
		if _, exists := approved[s.ID]; exists {
			t.Fatalf("duplicate Pi model approval %s", s.ID)
		}
		approved[s.ID] = s
	})
	seen := make(map[ID]bool, len(c.entries))
	for _, path := range files {
		readSnapshots(t, path, func(s snapshot) {
			if seen[s.ID] {
				t.Errorf("duplicate snapshot %s", s.ID)
			}
			seen[s.ID] = true
			t.Run(string(s.ID), func(t *testing.T) { checkSnapshot(t, c, s, approved[s.ID]) })
		})
	}
	for id := range approved {
		if !seen[id] {
			t.Errorf("Pi model approval has no cxp snapshot: %s", id)
		}
	}
	if len(seen) != len(c.entries) {
		t.Fatalf("got %d snapshot IDs for %d messages", len(seen), len(c.entries))
	}
	for id := range c.entries {
		if !seen[id] {
			t.Errorf("no cxp snapshot for %s", id)
		}
	}
}

func readSnapshots(t *testing.T, path string, check func(snapshot)) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), maxTemplateBytes)
	for sc.Scan() {
		var s snapshot
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		check(s)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
}

func checkSnapshot(t *testing.T, c *Catalog, s, approved snapshot) {
	t.Helper()
	if len(s.Sources) == 0 {
		t.Fatal("missing source")
	}
	location := regexp.MustCompile(`^internal/[a-z_/]+\.go:[1-9][0-9]*:[1-9][0-9]*$`)
	for _, source := range s.Sources {
		if !location.MatchString(source) {
			t.Fatalf("invalid source location %q", source)
		}
	}
	m, ok := c.entries[s.ID]
	if !ok {
		t.Fatalf("snapshot has no message, cxp %v", s.Sources)
	}
	want := replaceApproved(excludeRetiredHelp(t, s))
	kinds := s.Args
	if approved.ID != "" {
		want, kinds = approved.Text, approved.Args
	}
	if m.Text != want || m.Args != kinds || m.Role != s.Role || m.Printf != s.Printf {
		t.Fatalf("cxp %v\ngot  %+v\nwant %q (role %q, args %q, printf %v)",
			s.Sources, m, want, s.Role, kinds, s.Printf)
	}
	args := sampleArgs(t, kinds)
	if s.Printf {
		want = fmt.Sprintf(want, args...)
		if strings.Contains(want, "%!") {
			t.Fatalf("invalid cxp format string or arguments, cxp %v: %q", s.Sources, want)
		}
	}
	doc, err := c.Render(s.ID, args...)
	if err != nil {
		t.Fatal(err)
	}
	if text := documentText(doc, s.Role); text != want {
		t.Errorf("cxp %v\ngot  %q\nwant %q", s.Sources, text, want)
	}
}

func documentText(doc RichDoc, role role) string {
	switch role {
	case labelRole:
		return doc.Label
	case footerRole:
		return doc.Footer
	case noteRole:
		return doc.Notes[0].Text
	}
	return doc.Markdown
}

// The ordering preserves the longer C6 phrase before replacing Codex.
func replaceApproved(text string) string {
	return strings.NewReplacer(
		"Model: Codex account default", "Model: Pi default",
		"codex-helper-outbox:", "pih-outbox:",
		"CXP Machine Inbox", "PIH Machine Inbox",
		"cxp teams", "pih teams",
		"cxp skills", "pih skills",
		"`codex update", "`pi update",
		"@codex", "@pi",
		"(New Agent)", "(New Session)",
		"Codex", "Pi",
	).Replace(text)
}

func excludeRetiredHelp(t *testing.T, s snapshot) string {
	t.Helper()
	lines := strings.Split(s.Text, "\n")
	for _, line := range s.Omit {
		if line < 0 || line >= len(lines) {
			t.Fatalf("invalid removed help line %d", line)
		}
		switch {
		case s.ID == ControlAdvancedHelp && strings.HasPrefix(lines[line], "- `cxp skills migrate`"):
		case (s.ID == WorkHelp || s.ID == WorkAdvancedHelp) && strings.HasPrefix(lines[line], "`helper goal`"):
		default:
			t.Fatalf("unapproved removed help line %q", lines[line])
		}
		lines = append(lines[:line], lines[line+1:]...)
	}
	if s.Trim != "" {
		switch {
		case s.ID == WorkHelp && s.Trim == ", grouped by model and service tier":
			return strings.Replace(strings.Join(lines, "\n"), s.Trim, ", grouped by model", 1)
		case s.ID == WorkAdvancedHelp && s.Trim == " by model/service-tier combination, cache/context analysis, and rate-limit metadata when Codex recorded it":
			return strings.Replace(strings.Join(lines, "\n"), s.Trim, " by model, cache/context analysis, and cost", 1)
		default:
			t.Fatalf("unapproved help deletion %q", s.Trim)
		}
	}
	return strings.Join(lines, "\n")
}

func sampleArgs(t *testing.T, kinds string) []any {
	t.Helper()
	args := make([]any, 0, len(kinds))
	for i, kind := range kinds {
		switch kind {
		case 's', 'q', 'v':
			args = append(args, fmt.Sprintf("Codex @codex 参数 %d", i))
		case 'd', 'x':
			args = append(args, 10+i)
		case 'f':
			args = append(args, 12.5)
		default:
			t.Fatalf("no sample argument for %%%c", kind)
		}
	}
	return args
}

func testCatalog(t testing.TB) *Catalog {
	t.Helper()
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func BenchmarkRenderPartLabel(b *testing.B) {
	c := testCatalog(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Render(PartLabel, 1, 2); err != nil {
			b.Fatal(err)
		}
	}
}
