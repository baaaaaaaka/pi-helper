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
	if len(fields) != 4 {
		return approval{}, fmt.Errorf("expected four approval fields: %q", row)
	}
	before, e1 := strconv.Unquote(fields[2])
	after, e2 := strconv.Unquote(fields[3])
	if e1 != nil || e2 != nil || before == after || !strings.HasSuffix(before, "\n") ||
		(after != "" && !strings.HasSuffix(after, "\n")) {
		return approval{}, fmt.Errorf("expected a change to complete transcript lines: %q", row)
	}
	return approval{ux: fields[0], path: fields[1], before: before, after: after}, nil
}

func uxApproved(doc, id string) bool {
	_, tail, ok := strings.Cut(doc, "\n### "+id+" ")
	if !ok {
		return false
	}
	item, _, _ := strings.Cut(tail, "\n##")
	return strings.Contains(item, "\n- 审批：批准") || strings.Contains(item, "\n- 审批：保留性批准")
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
	text := "\n" + base
	for _, rule := range rules {
		if rule.path != path {
			continue
		}
		before := "\n" + rule.before
		at := strings.Index(text, before)
		if at < 0 || strings.Contains(text[at+1:], before) {
			return "", fmt.Errorf("%s approval for %s must match exactly one block", rule.ux, path)
		}
		text = text[:at+1] + rule.after + text[at+len(before):]
		if len(text) > diff.MaxGoldenBytes+1 {
			return "", fmt.Errorf("approved golden exceeds %d bytes", diff.MaxGoldenBytes)
		}
	}
	return text[1:], nil
}
