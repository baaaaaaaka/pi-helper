package engine

import (
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
)

func TestPiUsageTotalsCountEachForkOnce(t *testing.T) {
	t.Parallel()
	usage := func(path string, tokens int64) transcript.RolloutUsage {
		return transcript.RolloutUsage{Path: path, Stats: transcript.TokenStats{
			NativePi: true, Info: transcript.UsageInfo{Total: transcript.TokenUsage{Total: tokens}},
		}}
	}
	parent, child := usage("parent", 10), usage("child", 5)
	totals := piUsageTotals{seen: map[string]bool{}}
	totals.add([]transcript.RolloutUsage{parent, child})
	totals.add([]transcript.RolloutUsage{child})
	if got := transcript.Aggregate(totals.stats).Overall().Total; got != 15 {
		t.Fatalf("total %d, want 15", got)
	}
}
