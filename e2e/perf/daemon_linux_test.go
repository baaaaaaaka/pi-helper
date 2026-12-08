package perf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const (
	daemonWindow       = 10 * time.Minute
	appendInterval     = time.Second
	daemonStartupLimit = 2 * time.Minute
)

func TestDaemonCPU(t *testing.T) {
	longTest(t)
	if os.Getenv("PIH_PERF_CONTAINER") != "1" {
		t.Skip("run in a disposable offline container with PIH_PERF_CONTAINER=1")
	}
	_, docker := os.Stat("/.dockerenv")
	_, podman := os.Stat("/run/.containerenv")
	if docker != nil && podman != nil {
		t.Fatal("no Docker or Podman container marker found")
	}
	binDir := t.TempDir()
	pih, measure := filepath.Join(binDir, "pih"), filepath.Join(binDir, "measure")
	compile(t, pih, "build", "-o", pih, "./cmd/pih")
	compile(t, measure, "build", "-o", measure, "./tools/bench/measure")
	bench := buildBench(t)
	for _, load := range []string{"idle", "append", "io"} {
		t.Run(load, func(t *testing.T) {
			graph := fakegraph.New(fakegraph.Options{})
			t.Cleanup(graph.Close)
			model := fakemodel.New()
			t.Cleanup(model.Close)
			env := harness.NewEnv(t, graph)
			fixture := prepareDaemonFixture(t, env, graph, model, bench, load)
			sut := startDaemon(t, graph, env, pih)
			verifyDaemonPi(t, sut, env, model)
			if load == "io" {
				traceDaemon(t, sut.PID(), fixture.anchor, env)
				return
			}
			from := time.Now()
			samplerErr := watchDaemon(t, measure, sut.PID(), bench, fixture.big)
			end := time.Now()
			check(t, sut.Stop(t.Context()))
			reads, members := logGraphRate(t, graph.Requests(fakegraph.RequestFilter{Instance: sut.Instance()}), from, end)
			if load == "idle" && (reads != 0 || members != 0) {
				t.Errorf("idle work chats used %d message reads and %d member checks", reads, members)
			}
			if fixture.big != "" {
				verifyAppendProgress(t, fixture.anchor)
			}
			ticks, err := daemonTicks(sut.Output(), from, end)
			check(t, err)
			t.Logf("daemon loop ticks: %s", ticks)
			check(t, errors.Join(samplerErr, ticks.budgetError()))
		})
	}
}

func startDaemon(t *testing.T, graph *fakegraph.Server, env *harness.Env, binary string) *harness.ProcessSUT {
	t.Helper()
	cfg := harness.SUTConfig{Graph: graph, Env: env, Seam: harness.Seam{ProductionTiming: true}}
	sut := harness.NewProcessSUT(cfg, harness.ProcessSpec{
		Name: "perf", Binary: binary, Args: []string{"daemon", "run"}, Env: cfg.ProcessEnv,
	})
	check(t, sut.Start(t.Context()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), harness.StopWithin)
		defer cancel()
		if err := sut.Stop(ctx); err != nil {
			t.Errorf("daemon shutdown: %v\n%s", err, sut.Output())
		}
	})
	waitDaemonReady(t, sut, func() bool {
		return strings.Contains(sut.Output(), "pih-perf-tick mirror ") &&
			len(graph.Requests(fakegraph.RequestFilter{ChatID: perfControl, Method: "GET", Instance: sut.Instance(), OnlyOK: true})) > 0
	})
	return sut
}

func waitDaemonReady(t *testing.T, sut *harness.ProcessSUT, done func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), daemonStartupLimit)
	defer cancel()
	tick := time.NewTicker(engineProbeInterval)
	defer tick.Stop()
	for range daemonStartupLimit / engineProbeInterval {
		if !sut.Running() {
			t.Fatalf("daemon exited: %v\n%s", sut.ExitErr(), sut.Output())
		}
		if done() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("daemon was not ready: %s", sut.Output())
		case <-tick.C:
		}
	}
	t.Fatalf("daemon was not ready: %s", sut.Output())
}

const engineProbeInterval = 250 * time.Millisecond

func watchDaemon(t *testing.T, measure string, pid int, bench, big string) error {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	window := measurementWindow()
	args := []string{"-pid", strconv.Itoa(pid), "-duration", window.String()}
	if big == "" {
		if window == daemonWindow {
			args = append(args, "-budget", "idle")
		}
		out, err := exec.CommandContext(ctx, measure, args...).CombinedOutput()
		t.Logf("B-CPU-1/2 idle: %s", out)
		return err
	}
	type appendResult struct {
		rounds int
		err    error
	}
	done := make(chan appendResult, 1)
	go func() {
		rounds, err := appendBig(ctx, bench, big, window)
		done <- appendResult{rounds, err}
	}()
	stdout, measureErr := exec.CommandContext(ctx, measure, args...).CombinedOutput()
	cancel()
	result := <-done
	t.Logf("B-CPU-5 append (%d rounds): %s", result.rounds, stdout)
	return errors.Join(result.err, measureErr, checkAppendPeak(stdout))
}

func appendBig(ctx context.Context, bench, big string, window time.Duration) (int, error) {
	tick := time.NewTicker(appendInterval)
	defer tick.Stop()
	rounds := 0
	expected := int(window / appendInterval)
	for round := 1; round <= expected+1; round++ {
		select {
		case <-ctx.Done():
			if rounds < expected-1 {
				return rounds, fmt.Errorf("completed %d append rounds, want at least %d", rounds, expected-1)
			}
			return rounds, nil
		case <-tick.C:
		}
		// Let an in-progress round finish all five files on shutdown.
		if out, err := exec.Command(bench, "append-big", "-out", big, "-round", strconv.Itoa(round)).CombinedOutput(); err != nil {
			return rounds, fmt.Errorf("append round %d: %w: %s", round, err, out)
		}
		rounds++
	}
	return rounds, nil
}

func checkAppendPeak(output []byte) error {
	var report struct {
		Peak *float64 `json:"max_cpu_percent_1s"`
	}
	if err := json.Unmarshal(output, &report); err != nil {
		return err
	}
	if report.Peak == nil || *report.Peak > 10 {
		return fmt.Errorf("B-CPU-5 1 s peak exceeds 10%% or is missing")
	}
	return nil
}
