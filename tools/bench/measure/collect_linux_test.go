//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMeasureSamples(t *testing.T) {
	start := time.Unix(0, 0)
	first := sample{start, reading{counters{ticks: 50, writes: 9}, 80}}
	step := 0
	next := func() (sample, error) {
		step++
		ticks := 50 + max(0, min(step-3, 10))*2
		return sample{
			start.Add(time.Duration(step) * sampleInterval),
			reading{counters{ticks: uint64(ticks), writes: 9 + uint64(step)}, uint64(90 - step)},
		}, nil
	}
	got, err := observe(first, 2*time.Second, next)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(got.AverageCPUPercent-10) > 0.001 || math.Abs(got.MaxCPUPercent1s-20) > 0.001 ||
		got.PeakRSSBytes != 89 || got.WriteSyscalls != 20 || got.Samples != 21 {
		t.Fatalf("unexpected report: %+v", got)
	}
}

func TestCPUWindowInterpolatesDelayedSamples(t *testing.T) {
	start := time.Unix(0, 0)
	var window cpuWindow
	for i, at := range []int{0, 110, 205, 300, 415, 501, 603, 704, 806, 911, 1010, 1110} {
		window.add(cpuPoint{start.Add(time.Duration(at) * time.Millisecond), uint64(i)})
	}
	if math.Abs(window.maxPercent-10) > 0.001 {
		t.Fatalf("maximum = %f, want 10%%", window.maxPercent)
	}
}

func TestObserveRejectsCounterLoss(t *testing.T) {
	start := time.Unix(0, 0)
	first := sample{start, reading{counters{ticks: 50}, 80}}
	_, err := observe(first, time.Second, func() (sample, error) {
		return sample{start.Add(sampleInterval), reading{counters{ticks: 40}, 80}}, nil
	})
	if err == nil {
		t.Fatal("counter loss should fail the measurement")
	}
}

func TestMeasureReport(t *testing.T) {
	take := func(pid int, duration time.Duration) (report, error) {
		if pid != 123 || duration != idleDuration {
			return report{}, fmt.Errorf("unexpected target %d %s", pid, duration)
		}
		return report{AverageCPUPercent: 0.2, MaxCPUPercent1s: 10, PeakRSSBytes: 32, WriteSyscalls: 1}, nil
	}
	var out bytes.Buffer
	args := []string{"-pid", "123", "-budget", "idle", "-max-rss-bytes", "32", "-max-write-syscalls", "0"}
	if err := run(args, &out, take); !errors.Is(err, errBudgetFailed) {
		t.Fatalf("expected budget failure, got %v", err)
	}
	var got report
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || got.PID != 123 || got.Verdict != "fail" || len(got.Budgets) != 4 ||
		got.Budgets[0].Verdict != "pass" || got.Budgets[1].Verdict != "pass" || got.Budgets[2].Verdict != "pass" {
		t.Fatalf("unexpected JSON report: %s", out.Bytes())
	}
	out.Reset()
	if err := run(args[:len(args)-2], &out, take); err != nil || !bytes.Contains(out.Bytes(), []byte(`"verdict":"pass"`)) {
		t.Fatalf("expected budget pass: %s, %v", out.Bytes(), err)
	}
}

func TestProcTreeExcludesOtherProcesses(t *testing.T) {
	dir := t.TempDir()
	makeProc(t, dir, 5, 1, 100, 1, 1, 5)
	makeProc(t, dir, 9, 5, 200, 2, 3, 9)
	makeProc(t, dir, 12, 9, 300, 4, 5, 12)
	makeProc(t, dir, 15, 1, 400, 50, 50, 100)
	fs := procFS{dir, 4096}
	s := treeSampler{fs: fs, pid: 5}
	got, err := s.read()
	if err != nil {
		t.Fatal(err)
	}
	want := reading{counters{ticks: 16, readBytes: 26, writeBytes: 52, readChars: 78, writeChars: 104, writes: 26}, 26 * 4096}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	makeProc(t, dir, 5, 1, 900, 1, 1, 5)
	if _, err := s.read(); err == nil {
		t.Fatal("PID reuse should fail the measurement")
	}
}

func makeProc(t *testing.T, root string, pid, parent, start, cpu, reaped, rss int) {
	t.Helper()
	dir := filepath.Join(root, fmt.Sprint(pid))
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("%d (name ) here) S %d 0 0 0 0 0 0 0 0 0 %d 0 %d 0 0 0 1 0 %d 0 %d\n", pid, parent, cpu, reaped, start, rss)
	io := fmt.Sprintf("rchar: %d\nwchar: %d\nsyscr: 3\nsyscw: %d\nread_bytes: %d\nwrite_bytes: %d\ncancelled_write_bytes: 0\n", rss*3, rss*4, rss, rss, rss*2)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "io"), []byte(io), 0644); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkProcTree(b *testing.B) {
	s := treeSampler{fs: procFS{"/proc", uint64(os.Getpagesize())}, pid: os.Getpid()}
	b.ReportAllocs()
	for range b.N {
		if _, err := s.read(); err != nil {
			b.Fatal(err)
		}
	}
}
