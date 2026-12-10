package engine

import (
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
)

func TestPrioritizeRecentPiSessions(t *testing.T) {
	t.Parallel()
	now := time.Unix(100, 0)
	batch := []transcript.Found{
		{Path: "older", Info: transcript.FileInfo{MTime: now.Add(-time.Hour)}},
		{Path: "b", Info: transcript.FileInfo{MTime: now}},
		{Path: "a", Info: transcript.FileInfo{MTime: now}},
	}
	prioritizeRecentPiSessions(batch)
	for i, want := range [...]string{"a", "b", "older"} {
		if got := batch[i].Path; got != want {
			t.Fatalf("session %d = %q, want %q", i, got, want)
		}
	}
}

func BenchmarkPrioritizeRecentPiSessions(b *testing.B) {
	var input, batch [transcript.DiscoveryBatch]transcript.Found
	for i := range input {
		input[i].Info.MTime = time.Unix(int64(i*17%len(input)), 0)
	}
	b.ReportAllocs()
	for b.Loop() {
		copy(batch[:], input[:])
		prioritizeRecentPiSessions(batch[:])
	}
}
