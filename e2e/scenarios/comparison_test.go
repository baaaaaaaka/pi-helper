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
	rule := approval{ux: "H5", path: path,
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

func TestApprovalRequiresUniqueWholeLines(t *testing.T) {
	path := goldenPath("turns", "fixture")
	rules := []approval{{ux: "H5", path: path, before: "old\n", after: "new\n"}}
	for _, base := range [...]string{"not old\n", "old\nold\n", "old\nother\nold\n"} {
		if _, err := applyApprovals(path, base, rules); err == nil {
			t.Errorf("ambiguous approval matched %q", base)
		}
	}
}
