package perf

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/cli"
)

const (
	daemonWindow       = 10 * time.Minute
	appendInterval     = time.Second
	daemonStartupLimit = 2 * time.Minute
)

func TestDaemonCPU(t *testing.T) {
	longTest(t)
	if !hasDaemonCommand(t) {
		t.Skip("M24 daemon run is absent on this revision")
	}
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
	for _, load := range []string{"idle", "append"} {
		t.Run(load, func(t *testing.T) {
			graph := fakegraph.New(fakegraph.Options{})
			t.Cleanup(graph.Close)
			env := harness.NewEnv(t, graph)
			index := generate(t, bench, "L-INDEX")
			big := installDaemonFixtures(t, env, bench, index, load)
			sut := startDaemon(t, graph, env, pih)
			watchDaemon(t, measure, sut.PID(), bench, big)
		})
	}
}

func hasDaemonCommand(t *testing.T) bool {
	t.Helper()
	for _, check := range []struct {
		args    []string
		command string
	}{
		{[]string{"--help"}, "daemon"},
		{[]string{"daemon", "--help"}, "run"},
	} {
		var help bytes.Buffer
		code := cli.Execute(t.Context(), check.args, bytes.NewReader(nil), &help, io.Discard)
		item := regexp.MustCompile("(?m)^  " + check.command + "[ \\t]")
		if code != 0 || !item.Match(help.Bytes()) {
			return false
		}
	}
	return true
}

func installDaemonFixtures(t *testing.T, env *harness.Env, bench, index, load string) string {
	t.Helper()
	check(t, os.Remove(env.SessionsDir))
	indexSessions := filepath.Join(index, "sessions")
	if load == "idle" {
		check(t, os.Symlink(indexSessions, env.SessionsDir))
		return ""
	}
	big := generate(t, bench, "L-BIG")
	bigSessions := filepath.Join(big, "sessions")
	dirs, err := os.ReadDir(indexSessions)
	check(t, err)
	for _, dir := range dirs {
		check(t, os.Rename(filepath.Join(indexSessions, dir.Name()), filepath.Join(bigSessions, dir.Name())))
	}
	check(t, os.Symlink(bigSessions, env.SessionsDir))
	return big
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
		check(t, sut.Stop(ctx))
	})
	// A read from the daemon confirms it reached the running Teams loop.
	ctx, cancel := context.WithTimeout(t.Context(), daemonStartupLimit)
	defer cancel()
	tick := time.NewTicker(engineProbeInterval)
	defer tick.Stop()
	for range daemonStartupLimit / engineProbeInterval {
		if !sut.Running() {
			t.Fatalf("daemon exited: %v\n%s", sut.ExitErr(), sut.Output())
		}
		if len(graph.Requests(fakegraph.RequestFilter{Method: "GET", Instance: sut.Instance(), OnlyOK: true})) > 0 {
			return sut
		}
		select {
		case <-ctx.Done():
			t.Fatalf("daemon was not ready: %s", sut.Output())
		case <-tick.C:
		}
	}
	t.Fatalf("daemon was not ready: %s", sut.Output())
	return nil
}

const engineProbeInterval = 250 * time.Millisecond

func watchDaemon(t *testing.T, measure string, pid int, bench, big string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	args := []string{"-pid", strconv.Itoa(pid), "-duration", daemonWindow.String()}
	if big == "" {
		run(t, exec.CommandContext(ctx, measure, append(args, "-budget", "idle")...))
		return
	}
	done := make(chan error, 1)
	go func() { done <- appendBig(ctx, bench, big) }()
	stdout, measureErr := exec.CommandContext(ctx, measure, args...).CombinedOutput()
	cancel()
	appendErr := <-done
	t.Logf("B-CPU-5 append: %s", stdout)
	check(t, errors.Join(appendErr, measureErr, checkAppendPeak(stdout)))
}

func appendBig(ctx context.Context, bench, big string) error {
	tick := time.NewTicker(appendInterval)
	defer tick.Stop()
	rounds := 0
	for round := 1; round <= int(daemonWindow/appendInterval)+1; round++ {
		select {
		case <-ctx.Done():
			if rounds == 0 {
				return fmt.Errorf("no append round completed")
			}
			return nil
		case <-tick.C:
		}
		// Let an in-progress round finish all five files on shutdown.
		if out, err := exec.Command(bench, "append-big", "-out", big, "-round", strconv.Itoa(round)).CombinedOutput(); err != nil {
			return fmt.Errorf("append round %d: %w: %s", round, err, out)
		}
		rounds++
	}
	return nil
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
