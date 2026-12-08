// Package diff compares pih golden transcripts with the frozen cxp corpus.
package diff

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const MaxGoldenBytes = 16 << 20
const maxGoldenLines = 100_000
const maxManifestEntries = 4096
const maxManifestBytes = 1 << 20

type Manifest map[string][sha256.Size]byte

func ReadManifest(r io.Reader) (Manifest, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxManifestBytes {
		return nil, fmt.Errorf("manifest exceeds size limit")
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	out := make(Manifest)
	for sc.Scan() {
		if len(out) == maxManifestEntries {
			return nil, fmt.Errorf("manifest exceeds entry limit")
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 2 || parts[1] == "." || !fs.ValidPath(parts[1]) {
			return nil, fmt.Errorf("invalid manifest row %q", line)
		}
		digest, err := hex.DecodeString(parts[0])
		if err != nil || len(digest) != sha256.Size {
			return nil, fmt.Errorf("invalid SHA-256 for %s", parts[1])
		}
		if _, ok := out[parts[1]]; ok {
			return nil, fmt.Errorf("duplicate manifest path %s", parts[1])
		}
		out[parts[1]] = [sha256.Size]byte(digest)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty manifest")
	}
	return out, nil
}

func (m Manifest) Goldens() []string {
	out := make([]string, 0, len(m))
	for path := range m {
		if strings.HasSuffix(path, ".golden") {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// Verify authenticates the frozen bytes before any approved edits are applied.
func (m Manifest) Verify(path string, baseline []byte) error {
	hash, ok := m[path]
	if !ok || !strings.HasSuffix(path, ".golden") {
		return fmt.Errorf("golden %q is absent from the manifest", path)
	}
	if err := checkGoldenBounds(baseline); err != nil {
		return err
	}
	if sha256.Sum256(baseline) != hash {
		return fmt.Errorf("%s failed frozen SHA-256 verification", path)
	}
	return nil
}

// Compare verifies the byte hash before normalizing and reports the remaining differences.
func (m Manifest) Compare(baselinePath, actualName string, baseline, actual []byte) (string, error) {
	if err := m.Verify(baselinePath, baseline); err != nil {
		return "", err
	}
	if err := checkGoldenBounds(actual); err != nil {
		return "", err
	}
	return compareGoldens(baselinePath, actualName, baseline, actual), nil
}

// CompareGoldens compares the approved baseline and actual transcript.
func CompareGoldens(baselinePath, actualName string, baseline, actual []byte) (string, error) {
	for _, text := range [][]byte{baseline, actual} {
		if err := checkGoldenBounds(text); err != nil {
			return "", err
		}
	}
	return compareGoldens(baselinePath, actualName, baseline, actual), nil
}

func checkGoldenBounds(text []byte) error {
	if len(text) > MaxGoldenBytes {
		return fmt.Errorf("golden exceeds %d bytes", MaxGoldenBytes)
	}
	if bytes.Count(text, []byte("\n")) > maxGoldenLines {
		return fmt.Errorf("golden exceeds line limit")
	}
	return nil
}

func compareGoldens(baselinePath, actualName string, baseline, actual []byte) string {
	if bytes.Equal(baseline, actual) {
		return ""
	}
	want := harness.NormalizeTranscript(withoutCallDiagnostics(string(baseline)))
	got := harness.NormalizeTranscript(withoutCallDiagnostics(string(actual)))
	oldLines, newLines := strings.Split(want, "\n"), strings.Split(got, "\n")
	return harness.UnifiedDiffLines(oldLines, newLines, baselinePath, actualName, approvedLines(oldLines))
}

const callDiagnosticsHeading = "== codex turns (per thread; threads by kind, directory and first prompt; turns in start order)"

func withoutCallDiagnostics(baseline string) string {
	const heading = "\n" + callDiagnosticsHeading + "\n"
	before, body, found := strings.Cut("\n"+baseline, heading)
	if !found {
		return baseline
	}
	// cxp writes a blank separator before each section. Keep the separator
	// only if another visible section follows the app-server diagnostics.
	_, next, found := strings.Cut(body, "\n== ")
	if !found {
		return strings.TrimPrefix(before, "\n")
	}
	return strings.TrimPrefix(before+"\n== "+next, "\n")
}
