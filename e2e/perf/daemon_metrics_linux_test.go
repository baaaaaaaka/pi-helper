package perf

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	tickLimit     = 20 * time.Millisecond
	profileWindow = time.Minute
	tickPrefix    = "pih-perf-tick "
)

func measurementWindow() time.Duration {
	if os.Getenv("PIH_PERF_PROFILE_DIR") != "" {
		return profileWindow
	}
	return daemonWindow
}

type tickStats struct {
	Count, Over int
	MaxNS       int64
}

type tickReport map[string]tickStats

func (r tickReport) String() string {
	b, _ := json.Marshal(r)
	return string(b)
}

func (r tickReport) budgetError() error {
	for _, loop := range []string{"receiver", "sender", "runner", "mirror", "mirror-gap", "activity", "maintenance", "media", "notifier", "teams-status", "local-status", "mailbox", "host-reap"} {
		if r[loop].Count == 0 {
			return fmt.Errorf("no samples for %s", loop)
		}
	}
	for loop, sample := range r {
		if sample.Over != 0 {
			return fmt.Errorf("B-CPU-3/5: %s took %s (limit %s)", loop, time.Duration(sample.MaxNS), tickLimit)
		}
	}
	return nil
}

const maxDaemonLogLines = 200_000

func daemonTicks(log string, from, until time.Time) (tickReport, error) {
	stats := make(tickReport)
	scan := bufio.NewScanner(strings.NewReader(log))
	for line := 0; line < maxDaemonLogLines && scan.Scan(); line++ {
		record, ok := strings.CutPrefix(scan.Text(), tickPrefix)
		if !ok {
			continue
		}
		f := strings.Fields(record)
		if len(f) != 3 {
			return nil, fmt.Errorf("invalid loop sample %q", record)
		}
		start, a := strconv.ParseInt(f[1], 10, 64)
		elapsed, b := strconv.ParseInt(f[2], 10, 64)
		if a != nil || b != nil || elapsed < 0 {
			return nil, fmt.Errorf("invalid loop sample %q", record)
		}
		if start < from.UnixNano() || start >= until.UnixNano() {
			continue
		}
		s := stats[f[0]]
		s.Count++
		s.MaxNS = max(s.MaxNS, elapsed)
		if elapsed > tickLimit.Nanoseconds() {
			s.Over++
		}
		stats[f[0]] = s
	}
	if scan.Scan() || strings.HasPrefix(log, "…(process output truncated)") {
		return nil, fmt.Errorf("daemon tick log exceeded its limit")
	}
	return stats, scan.Err()
}

func TestDaemonTicksWindow(t *testing.T) {
	from, to := time.Unix(0, 100), time.Unix(0, 200)
	log := "unrelated\npih-perf-tick mirror 99 50000000\npih-perf-tick mirror 100 20000000\n" +
		"pih-perf-tick mirror 199 20000001\npih-perf-tick mirror 200 50000000\n"
	got, err := daemonTicks(log, from, to)
	check(t, err)
	if want := (tickStats{Count: 2, Over: 1, MaxNS: 20_000_001}); got["mirror"] != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
