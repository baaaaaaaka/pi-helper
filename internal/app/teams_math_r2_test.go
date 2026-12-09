package app

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestTeamsMathDiagnosticsAreRateLimited(t *testing.T) {
	var output bytes.Buffer
	now := time.Unix(1, 0)
	d := &diagnostics{out: &output, now: func() time.Time { return now }}
	const category = "Teams math dependency installation"
	d.failure(category)
	d.failure(category)
	if got := output.String(); got != category+" failed\n" {
		t.Fatalf("repeated failures emitted %q", got)
	}
	now = now.Add(snapshotInterval)
	d.failure(category)
	if got := strings.Count(output.String(), category+" failed\n"); got != 2 {
		t.Fatalf("new interval produced %d total lines: %s", got, &output)
	}
}
