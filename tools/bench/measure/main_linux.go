// Command measure samples a Linux process tree and checks performance budgets.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
)

const (
	idleDuration = 10 * time.Minute
	idleMeanCPU  = 0.2
	idleMaxCPU   = 10
)

var errBudgetFailed = errors.New("measurement exceeded budget")

type report struct {
	Version           int           `json:"version"`
	PID               int           `json:"pid"`
	DurationNS        int64         `json:"duration_ns"`
	SampleIntervalNS  int64         `json:"sample_interval_ns"`
	MaxSampleGapNS    int64         `json:"max_sample_gap_ns"`
	Samples           int           `json:"samples"`
	AverageCPUPercent float64       `json:"average_cpu_percent"`
	MaxCPUPercent1s   float64       `json:"max_cpu_percent_1s"`
	PeakRSSBytes      uint64        `json:"sampled_peak_rss_bytes"`
	ReadBytes         uint64        `json:"read_bytes"`
	WriteBytes        uint64        `json:"write_bytes"`
	ReadChars         uint64        `json:"rchar"`
	WriteChars        uint64        `json:"wchar"`
	WriteSyscalls     uint64        `json:"write_syscalls"`
	Budgets           []budgetCheck `json:"budgets"`
	Verdict           string        `json:"verdict"`
}

type budgetCheck struct {
	ID      string      `json:"id"`
	Metric  string      `json:"metric"`
	Limit   json.Number `json:"limit"`
	Verdict string      `json:"verdict"`
}

func main() {
	err := run(os.Args[1:], os.Stdout, watchPID)
	switch {
	case err == nil || errors.Is(err, flag.ErrHelp):
	case errors.Is(err, errBudgetFailed):
		os.Exit(1)
	default:
		fmt.Fprintln(os.Stderr, "measure:", err)
		os.Exit(2)
	}
}

func run(args []string, out io.Writer, measure func(int, time.Duration) (report, error)) error {
	flags := flag.NewFlagSet("measure", flag.ContinueOnError)
	flags.SetOutput(out)
	pid := flags.Int("pid", 0, "root PID")
	duration := flags.Duration("duration", idleDuration, "measurement duration, from 1s to 24h, in 100ms increments")
	mode := flags.String("budget", "none", "none or idle (B-CPU-1 and B-CPU-2, 10m minimum)")
	maxRSS := flags.Int64("max-rss-bytes", -1, "B-MEM-1 ceiling in bytes once calibrated")
	maxWrites := flags.Int64("max-write-syscalls", -1, "ceiling for process tree write syscalls")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := validate(*pid, flags.NArg(), *duration, *mode, *maxRSS, *maxWrites); err != nil {
		return err
	}
	result, err := measure(*pid, *duration)
	if err != nil {
		return err
	}
	result.Version, result.PID, result.SampleIntervalNS = 1, *pid, sampleInterval.Nanoseconds()
	result.Budgets = make([]budgetCheck, 0, 4)
	if *mode == "idle" {
		addBudget(&result, "B-CPU-1", "average_cpu_percent", idleMeanCPU, result.AverageCPUPercent)
		addBudget(&result, "B-CPU-2", "max_cpu_percent_1s", idleMaxCPU, result.MaxCPUPercent1s)
	}
	if *maxRSS >= 0 {
		addBudget(&result, "B-MEM-1", "sampled_peak_rss_bytes", uint64(*maxRSS), result.PeakRSSBytes)
	}
	if *maxWrites >= 0 {
		addBudget(&result, "write-syscalls", "write_syscalls", uint64(*maxWrites), result.WriteSyscalls)
	}
	return writeReport(out, result)
}

func validate(pid, positional int, duration time.Duration, mode string, maxRSS, maxWrites int64) error {
	switch {
	case pid < 1 || positional != 0:
		return errors.New("specify -pid PID and no positional arguments")
	case duration < windowDuration || duration > maxDuration || duration%sampleInterval != 0:
		return errors.New("duration must be from 1s to 24h, in 100ms increments")
	case mode != "none" && mode != "idle":
		return fmt.Errorf("unknown budget %q", mode)
	case mode == "idle" && duration < idleDuration:
		return errors.New("idle budget requires at least 10m")
	case maxRSS < -1 || maxWrites < -1:
		return errors.New("count ceilings must be non-negative or -1 to disable")
	}
	return nil
}

func (r *report) finish(elapsed time.Duration, peakCPU float64, c counters) {
	r.DurationNS = elapsed.Nanoseconds()
	r.AverageCPUPercent = cpuPercent(float64(c.ticks), elapsed)
	r.MaxCPUPercent1s = peakCPU
	r.ReadBytes, r.WriteBytes = c.readBytes, c.writeBytes
	r.ReadChars, r.WriteChars, r.WriteSyscalls = c.readChars, c.writeChars, c.writes
}

func addBudget[T float64 | uint64](r *report, id, metric string, limit, value T) {
	verdict := "pass"
	if value > limit {
		verdict = "fail"
		r.Verdict = verdict
	}
	r.Budgets = append(r.Budgets, budgetCheck{id, metric, json.Number(fmt.Sprint(limit)), verdict})
}

func writeReport(out io.Writer, r report) error {
	if len(r.Budgets) == 0 {
		r.Verdict = "unassessed"
	} else if r.Verdict == "" {
		r.Verdict = "pass"
	}
	if err := json.NewEncoder(out).Encode(r); err != nil {
		return err
	}
	if r.Verdict == "fail" {
		return errBudgetFailed
	}
	return nil
}
