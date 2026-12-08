package scenarios

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/diff"
)

const (
	scenarioPrefix = "internal/e2e/scenarios/"
	manifestPath   = "../baseline/MANIFEST"
	approvalsPath  = "../baseline/APPROVED-DIFFS.md"
	maxDocument    = 1 << 20
	gitLimit       = 10 * time.Second
)

type approval struct {
	ux, path, before, after string
	line                    int
}

func readDocument(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, maxDocument+1))
	if err := f.Close(); err != nil {
		return "", err
	}
	if readErr != nil {
		return "", readErr
	}
	if len(data) > maxDocument {
		return "", fmt.Errorf("%s exceeds %d bytes", path, maxDocument)
	}
	return string(data), nil
}

func readManifest(t *testing.T) diff.Manifest {
	t.Helper()
	data, err := readDocument(manifestPath)
	testOK(t, err)
	m, err := diff.ReadManifest(strings.NewReader(data))
	testOK(t, err)
	return m
}

func readApprovals(t *testing.T, m diff.Manifest) []approval {
	t.Helper()
	doc, err := readDocument(approvalsPath)
	testOK(t, err)
	ux, err := readDocument(uxPath)
	testOK(t, err)
	_, tail, opened := strings.Cut(doc, "```tsv\n")
	table, rest, closed := strings.Cut(tail, "```\n")
	if !opened || !closed || strings.Contains(rest, "```tsv") {
		t.Fatal("APPROVED-DIFFS.md must have exactly one tsv block")
	}
	var rules []approval
	for _, line := range strings.Split(strings.TrimSuffix(table, "\n"), "\n") {
		if line == "" {
			continue
		}
		rule, err := parseApproval(line)
		testOK(t, err)
		if !uxApproved(ux, rule.ux) {
			t.Fatalf("approval cites UX item %q without explicit approval", rule.ux)
		}
		if _, ok := m[rule.path]; !ok || !scenarioGolden(rule.path) {
			t.Fatalf("approval cites a non-scenario golden %s", rule.path)
		}
		rules = append(rules, rule)
	}
	return rules
}

func parseApproval(row string) (approval, error) {
	fields := strings.Split(row, "\t")
	if len(fields) != 5 {
		return approval{}, fmt.Errorf("expected five approval fields: %q", row)
	}
	line, e1 := strconv.Atoi(fields[2])
	before, e2 := strconv.Unquote(fields[3])
	after, e3 := strconv.Unquote(fields[4])
	if e1 != nil || e2 != nil || e3 != nil || line < 1 || before == after || !strings.HasSuffix(before, "\n") ||
		(after != "" && !strings.HasSuffix(after, "\n")) {
		return approval{}, fmt.Errorf("expected a change to complete transcript lines: %q", row)
	}
	return approval{ux: fields[0], path: fields[1], line: line, before: before, after: after}, nil
}

func uxApproved(doc, id string) bool {
	_, tail, ok := strings.Cut(doc, "\n### "+id+" ")
	if !ok {
		return false
	}
	item, _, _ := strings.Cut(tail, "\n##")
	return strings.Contains(item, "\n- 审批：批准") || strings.Contains(item, "\n- 审批：保留性批准") ||
		(id == "R3" && strings.Contains(item, "\n- 审批：直接用 pi 自带的 `setModel` / `setThinkingLevel`  就行，不用增加更多的机制"))
}

func scenarioGolden(path string) bool {
	return strings.HasPrefix(path, scenarioPrefix) && strings.HasSuffix(path, ".golden")
}

func goldenPath(family, id string) string {
	return scenarioPrefix + family + "/testdata/" + id + ".golden"
}

type boundedGolden struct{ bytes.Buffer }

func (b *boundedGolden) Write(p []byte) (int, error) {
	if len(p) > diff.MaxGoldenBytes-b.Len() {
		return 0, fmt.Errorf("frozen golden exceeds %d bytes", diff.MaxGoldenBytes)
	}
	return b.Buffer.Write(p)
}

func sourceGolden(repo, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "show", "origin/main:"+path)
	var out boundedGolden
	cmd.Stdout, cmd.Stderr = &out, os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("read %s from cxp origin/main: %w", path, err)
	}
	return out.Bytes(), nil
}

func TestFrozenApprovalLines(t *testing.T) {
	repo := os.Getenv(baselineEnv)
	if repo == "" {
		t.Skip("set PIH_CXP_BASELINE_REPO to verify approvals against frozen bytes")
	}
	manifest := readManifest(t)
	rules := readApprovals(t, manifest)
	scenarios := make(map[string]bool)
	for _, rule := range rules {
		scenarios[rule.path] = true
	}
	for path := range scenarios {
		base, err := sourceGolden(repo, path)
		testOK(t, err)
		if sha256.Sum256(base) != manifest[path] {
			t.Errorf("frozen baseline checksum mismatch: %s", path)
			continue
		}
		_, err = applyApprovals(path, string(base), rules)
		testOK(t, err)
	}
	t.Logf("verified %d approved line edits against %d frozen files", len(rules), len(scenarios))
}

func compareTranscript(t *testing.T, family, id, actual string) {
	t.Helper()
	repo := os.Getenv(baselineEnv)
	if !filepath.IsAbs(repo) {
		t.Fatalf("%s must name the local cxp repository inside the container", baselineEnv)
	}
	m := readManifest(t)
	path := goldenPath(family, id)
	if _, ok := m[path]; !ok {
		t.Fatalf("%s has no frozen golden in MANIFEST", path)
	}
	base, err := sourceGolden(repo, path)
	testOK(t, err)
	report, err := compareApproved(m, path, base, []byte(actual), readApprovals(t, m))
	testOK(t, err)
	if report != "" {
		t.Errorf("GOLDEN %s: unapproved transcript difference\n%s", id, report)
	}
}

func compareApproved(m diff.Manifest, path string, base, actual []byte, rules []approval) (string, error) {
	report, err := m.Compare(path, "pih/"+path, base, actual)
	if err != nil {
		return "", err
	}
	adjusted, err := applyApprovals(path, string(base), rules)
	if err != nil {
		return "", err
	}
	if adjusted == string(base) {
		return report, nil
	}
	// Compare has already authenticated the unmodified bytes against MANIFEST.
	expected := []byte(adjusted)
	derived := diff.Manifest{path: sha256.Sum256(expected)}
	return derived.Compare(path, "pih/"+path, expected, actual)
}

func applyApprovals(path, base string, rules []approval) (string, error) {
	var scoped []approval
	for _, rule := range rules {
		if rule.path == path {
			scoped = append(scoped, rule)
		}
	}
	if len(scoped) == 0 {
		return base, nil
	}
	sort.Slice(scoped, func(i, j int) bool { return scoped[i].line < scoped[j].line })
	lines := strings.SplitAfter(base, "\n")
	var result strings.Builder
	at := 0
	for _, rule := range scoped {
		start := rule.line - 1
		end := start + strings.Count(rule.before, "\n")
		if start < at || end > len(lines) || strings.Join(lines[start:end], "") != rule.before {
			return "", fmt.Errorf("%s approval for %s:%d must match exact, non-overlapping lines", rule.ux, path, rule.line)
		}
		result.WriteString(strings.Join(lines[at:start], ""))
		if len(rule.after) > diff.MaxGoldenBytes-result.Len() {
			return "", fmt.Errorf("approved golden exceeds %d bytes", diff.MaxGoldenBytes)
		}
		result.WriteString(rule.after)
		at = end
	}
	result.WriteString(strings.Join(lines[at:], ""))
	if result.Len() > diff.MaxGoldenBytes {
		return "", fmt.Errorf("approved golden exceeds %d bytes", diff.MaxGoldenBytes)
	}
	return result.String(), nil
}
