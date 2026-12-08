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
	if os.Getenv("PIH_PERF_PROFILE_DIR") != "" || os.Getenv("PIH_PERF_TRACE_DIR") != "" {
		return profileWindow
	}
	return daemonWindow
}

type tickStats struct {
	Count, WallOver, CPUOver int
	MaxWallNS, MaxCPUNS      int64
	TotalCPUNS               int64
	Long                     []tickRecord `json:",omitempty"`
}

type tickRecord struct {
	Start, Wall, CPU int64
	TID              int
}

const maxLongTicksPerLoop = 16

type tickReport map[string]tickStats

func (r tickReport) String() string {
	b, _ := json.Marshal(r)
	return string(b)
}

func (r tickReport) budgetError() error {
	for _, loop := range []string{"receiver", "chat-read", "sender", "runner", "mirror", "mirror-gap", "activity", "maintenance", "media", "notifier", "teams-status", "local-status", "mailbox", "host-reap"} {
		if r[loop].Count == 0 {
			return fmt.Errorf("no samples for %s", loop)
		}
	}
	for loop, sample := range r {
		if sample.CPUOver != 0 {
			return fmt.Errorf("B-CPU-3/5: %s used %s CPU (limit %s)", loop, time.Duration(sample.MaxCPUNS), tickLimit)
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
		loop, tick, err := parseTick(record)
		if err != nil {
			return nil, err
		}
		if tick.Start < from.UnixNano() || tick.Start >= until.UnixNano() {
			continue
		}
		s := stats[loop]
		s.add(tick)
		stats[loop] = s
	}
	if scan.Scan() || strings.HasPrefix(log, "…(process output truncated)") {
		return nil, fmt.Errorf("daemon tick log exceeded its limit")
	}
	return stats, scan.Err()
}

func parseTick(record string) (string, tickRecord, error) {
	f := strings.Fields(record)
	if len(f) != 5 {
		return "", tickRecord{}, fmt.Errorf("invalid loop sample %q", record)
	}
	start, a := strconv.ParseInt(f[1], 10, 64)
	wall, b := strconv.ParseInt(f[2], 10, 64)
	cpu, c := strconv.ParseInt(f[3], 10, 64)
	tid, d := strconv.Atoi(f[4])
	if a != nil || b != nil || c != nil || d != nil || wall < 0 || cpu < 0 || tid <= 0 {
		return "", tickRecord{}, fmt.Errorf("invalid loop sample %q", record)
	}
	return f[0], tickRecord{start, wall, cpu, tid}, nil
}

func (s *tickStats) add(tick tickRecord) {
	s.Count++
	s.MaxWallNS = max(s.MaxWallNS, tick.Wall)
	s.TotalCPUNS += tick.CPU
	s.MaxCPUNS = max(s.MaxCPUNS, tick.CPU)
	if tick.Wall > tickLimit.Nanoseconds() {
		s.WallOver++
		if len(s.Long) < maxLongTicksPerLoop {
			s.Long = append(s.Long, tick)
		}
	}
	if tick.CPU > tickLimit.Nanoseconds() {
		s.CPUOver++
	}
}

func TestDaemonTicksWindow(t *testing.T) {
	from, to := time.Unix(0, 100), time.Unix(0, 200)
	log := "unrelated\npih-perf-tick mirror 99 50000000 30000000 7\npih-perf-tick mirror 100 20000000 5000000 7\n" +
		"pih-perf-tick mirror 199 20000001 6000000 7\npih-perf-tick mirror 200 50000000 30000000 7\n"
	got, err := daemonTicks(log, from, to)
	check(t, err)
	mirror := got["mirror"]
	if mirror.Count != 2 || mirror.WallOver != 1 || mirror.CPUOver != 0 ||
		mirror.MaxWallNS != 20_000_001 || mirror.MaxCPUNS != 6_000_000 {
		t.Fatalf("unexpected mirror statistics %+v", mirror)
	}
	if len(mirror.Long) != 1 || mirror.Long[0] != (tickRecord{199, 20_000_001, 6_000_000, 7}) {
		t.Fatalf("unexpected long tick %+v", mirror.Long)
	}
}
