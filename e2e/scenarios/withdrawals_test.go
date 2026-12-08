package scenarios

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/diff"
)

func readWithdrawals(t *testing.T, manifest diff.Manifest) map[string]struct{} {
	t.Helper()
	doc, err := readDocument(approvalsPath)
	testOK(t, err)
	_, tail, opened := strings.Cut(doc, "<!-- withdrawn:begin -->\n")
	table, _, closed := strings.Cut(tail, "<!-- withdrawn:end -->")
	if !opened || !closed {
		t.Fatal("missing strict inventory withdrawals")
	}
	got := make(map[string]struct{})
	for _, line := range strings.Split(strings.TrimSuffix(table, "\n"), "\n") {
		id, ok := strings.CutPrefix(line, "- ")
		path := goldenPath("entry", id)
		_, exists := manifest[path]
		_, duplicate := got[path]
		if !ok || !exists || duplicate || !legacyMigrationID(id) {
			t.Fatalf("invalid strict inventory withdrawal: %q", line)
		}
		got[path] = struct{}{}
	}
	for _, path := range manifest.Goldens() {
		id := strings.TrimSuffix(filepath.Base(path), ".golden")
		if path == goldenPath("entry", id) && legacyMigrationID(id) {
			if _, ok := got[path]; !ok {
				t.Errorf("owner withdrew %s from the strict inventory", path)
			}
		}
	}
	return got
}

func legacyMigrationID(id string) bool {
	return strings.HasPrefix(id, "ENTRY-MIGRATE") || id == "ENTRY-AUTOMIGRATE" || id == "ENTRY-CONTROLSEEN"
}
