package scenarios

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/diff"
)

func TestApprovalScopeAndFrozenHash(t *testing.T) {
	path := goldenPath("turns", "fixture")
	base := []byte("title\n   | model - gpt-5-codex, tier - standard\n   | user text\n")
	m := diff.Manifest{path: sha256.Sum256(base)}
	rule := approval{ux: "H5", path: path, line: 2,
		before: "   | model - gpt-5-codex, tier - standard\n", after: "   | model - fake/probe\n"}
	ok := []byte("title\n   | model - fake/probe\n   | user text\n")
	report, err := compareApproved(m, path, base, ok, []approval{rule})
	if err != nil || report != "" {
		t.Fatalf("valid scoped approval: %q %v", report, err)
	}
	bad := []byte(strings.Replace(string(ok), "user text", "edited user text", 1))
	report, err = compareApproved(m, path, base, bad, []approval{rule})
	if err != nil || !strings.Contains(report, "+   | edited user text") {
		t.Fatalf("unapproved edit escaped: %q %v", report, err)
	}
	if _, err := compareApproved(m, path, ok, ok, []approval{rule}); err == nil {
		t.Fatal("changed frozen bytes accepted")
	}
	if report, err := compareApproved(m, path, base, base, []approval{rule}); err != nil || report == "" {
		t.Fatalf("required UX change was omitted: %q %v", report, err)
	}
	rule.path = goldenPath("turns", "different")
	report, err = compareApproved(m, path, base, ok, []approval{rule})
	if err != nil || report == "" {
		t.Fatalf("an approval applied to a different scenario: %q %v", report, err)
	}
}

func TestApprovalRequiresExactFrozenLines(t *testing.T) {
	path := goldenPath("turns", "fixture")
	rule := approval{ux: "H5", path: path, line: 2, before: "old\n", after: "new\n"}
	base := "old\nold\n"
	got, err := applyApprovals(path, base, []approval{rule})
	if err != nil || got != "old\nnew\n" {
		t.Fatalf("line-scoped approval: %q %v", got, err)
	}
	for _, rules := range [][]approval{
		{rule, rule},
		{{ux: "H5", path: path, line: 1, before: "ld\n", after: "new\n"}},
		{{ux: "H5", path: path, line: 3, before: "old\n", after: "new\n"}},
	} {
		if _, err := applyApprovals(path, base, rules); err == nil {
			t.Errorf("invalid approvals matched: %+v", rules)
		}
	}
}

func BenchmarkCompareApproved(b *testing.B) {
	path := goldenPath("turns", "fixture")
	const before, after = "   | model - gpt-5-codex, tier - standard\n", "   | model - fake/probe\n"
	const messages = 128
	body := strings.Repeat("   | model answer\n", messages)
	baseline := []byte("title\n" + before + body)
	actual := []byte("title\n" + after + body)
	manifest := diff.Manifest{path: sha256.Sum256(baseline)}
	rules := []approval{{ux: "H5", path: path, line: 2, before: before, after: after}}
	for b.Loop() {
		if report, err := compareApproved(manifest, path, baseline, actual, rules); err != nil || report != "" {
			b.Fatalf("compare = %q, %v", report, err)
		}
	}
}
