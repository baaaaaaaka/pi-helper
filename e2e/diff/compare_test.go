package diff_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/diff"
)

func compare(t *testing.T, base, got string) string {
	t.Helper()
	const path = "internal/e2e/scenarios/entry/testdata/probe.golden"
	manifest, err := diff.ReadManifest(strings.NewReader(fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(base)), path)))
	if err != nil {
		t.Fatal(err)
	}
	report, err := manifest.Compare(path, "probe", []byte(base), []byte(got))
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestApprovedReplacements(t *testing.T) {
	base := `== chat <chat:1> "🏠 Codex Control - e2ehost"
-- <msg:1> helper (html)
   | <!-- codex-helper-outbox:8afe0102 --> <p><strong>🤖 ✅ Codex answer:</strong></p>
   | <p>Read Codex docs and run cxp on examples.</p>
   | <a href="https://example.test/Codex%20session">Codex docs</a>
   | <p><strong>🔧 Helper:</strong> ✅ Codex finished responding.</p>
-- <msg:2> helper (html)
   | Model: Codex account default<br>
   | <code>cxp teams start</code>; <code>codex-proxy teams stop</code>
   | <code>cx status</code>; <code>codex status</code>; <code>@codex</code>
   | <code>codex update now</code> (New Agent)
-- <msg:3> owner (html)
   | <p>hey @codex say Codex answer</p>
== cli
$ cxp teams status
   exit 0
`
	got := `== chat <chat:1> "🏠 Pi Control - e2ehost"
-- <msg:1> helper (html)
   | <!-- pih-outbox:abfd0310 --> <p><strong>🤖 ✅ Pi answer:</strong></p>
   | <p>Read Codex docs and run cxp on examples.</p>
   | <a href="https://example.test/Codex%20session">Codex docs</a>
   | <p><strong>🔧 Helper:</strong> ✅ Pi finished responding.</p>
-- <msg:2> helper (html)
   | Model: Pi default<br>
   | <code>pih teams start</code>; <code>pih teams stop</code>
   | <code>pi status</code>; <code>pi status</code>; <code>@pi</code>
   | <code>pi update now</code> (New Session)
-- <msg:3> owner (html)
   | <p>hey @pi say Codex answer</p>
== cli
$ pih teams status
   exit 0
`
	if report := compare(t, base, got); report != "" {
		t.Fatal(report)
	}
	for from, to := range map[string]string{
		"Read Codex docs": "Read Pi docs", "say Codex answer": "say Pi answer",
		"Codex%20session": "Pi%20session", "run cxp": "run pih", "status\n   exit 0": "status\n   exit 1",
	} {
		if report := compare(t, base, strings.Replace(got, from, to, 1)); report == "" {
			t.Errorf("unapproved replacement passed: %s -> %s", from, to)
		}
	}
}

func TestUnapprovedInsertionDoesNotReportApprovedEdits(t *testing.T) {
	base := "== cli\n$ cxp teams status\n   exit 0\n"
	got := "== cli\n$ pih teams status\n   extra output\n   exit 0\n"
	r := compare(t, base, got)
	if !strings.Contains(r, "+   extra output") || strings.Contains(r, "-$ cxp") || strings.Contains(r, "+$ pih") {
		t.Fatal(r)
	}
}

func TestVolatileIdentityAndOneCharacterDiff(t *testing.T) {
	base := "pid 100 pid 100\n<p>stable</p>\n"
	if report := compare(t, base, "pid 200 pid 200\n<p>stable</p>\n"); report != "" {
		t.Fatal(report)
	}
	if report := compare(t, base, "pid 200 pid 201\n<p>stable</p>\n"); report == "" {
		t.Fatal("different identities matched")
	}
	report := compare(t, base, strings.Replace(base, "stable", "staple", 1))
	for _, want := range []string{"-<p>stable</p>", "+<p>staple</p>"} {
		if !strings.Contains(report, want) {
			t.Fatalf("missing %q in %s", want, report)
		}
	}
}

func TestFrozenCallDiagnosticsExcluded(t *testing.T) {
	const chat = "== chat <chat:1> \"title\"\n   | == codex turns\n   | user text\n"
	const calls = "\n== codex turns (per thread; threads by kind, directory and first prompt; turns in start order)\n" +
		"-- thread <uuid:1> (work)\n   turn model=gpt-5-codex effort=medium: answered\n" +
		"   prompt| user text\n"
	const upload = "\n== uploads\nfile: report.txt\n"
	const cli = "\n== cli\n$ cxp teams status\n   stdout| active\n"
	for _, tail := range []string{"", cli, upload + cli} {
		if report := compare(t, chat+calls+tail, chat+tail); report != "" {
			t.Fatal(report)
		}
	}
	for _, edit := range []struct{ before, after string }{
		{"user text", "user test"},
		{"   | == codex turns", "   | == codex turn"},
		{"stdout| active", "stdout| activE"},
		{"file: report.txt", "file: report.txT"},
	} {
		actual := strings.Replace(chat+upload+cli, edit.before, edit.after, 1)
		report := compare(t, chat+calls+upload+cli, actual)
		if !strings.Contains(report, edit.after) || strings.Contains(report, "prompt|") {
			t.Errorf("edit %q -> %q: %q", edit.before, edit.after, report)
		}
	}
}

func TestFrozenBaseline(t *testing.T) {
	repo := os.Getenv("PIH_CXP_BASELINE_REPO")
	if repo == "" {
		t.Skip("set PIH_CXP_BASELINE_REPO to run against the frozen cxp corpus")
	}
	f, err := os.Open("../baseline/MANIFEST")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	manifest, err := diff.ReadManifest(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range manifest.Goldens() {
		base, err := exec.CommandContext(t.Context(), "git", "-C", repo, "show", "origin/main:"+path).Output()
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if report, err := manifest.Compare(path, path, base, base); err != nil || report != "" {
			t.Fatalf("%s: %v\n%s", path, err, report)
		}
	}
	path := "internal/e2e/scenarios/turns/testdata/R-6.golden"
	base, err := exec.CommandContext(t.Context(), "git", "-C", repo, "show", "origin/main:"+path).Output()
	if err != nil {
		t.Fatal(err)
	}
	mutated := []byte(strings.Replace(string(base), "executed FIFO", "executed FIFX", 1))
	report, err := manifest.Compare(path, "one-character-mutation", base, mutated)
	if err != nil || !strings.Contains(report, "executed FIFX") {
		t.Fatalf("mutation: %v\n%s", err, report)
	}
	if _, err := manifest.Compare(path, path, mutated, mutated); err == nil {
		t.Fatal("changed baseline passed checksum verification")
	}
	t.Logf("%d frozen goldens matched themselves. The single-character mutation was reported.", len(manifest.Goldens()))
}
