package perf

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const sourceRoot = "../.."

const historyBudgetsFlag = "history-budgets"

var historyBudgets = flag.Bool(historyBudgetsFlag, false, "check history latency budgets in a dedicated test run")

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func run(t testing.TB, cmd *exec.Cmd) {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", cmd.Args, err, out)
	}
	if len(out) != 0 {
		t.Logf("%s", out)
	}
}

func compile(t *testing.T, path string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", args...)
	cmd.Dir = sourceRoot
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	run(t, cmd)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func buildBench(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "bench")
	compile(t, binary, "build", "-o", binary, "./tools/bench")
	return binary
}

func generate(t *testing.T, bench, fixture string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), fixture)
	run(t, exec.CommandContext(t.Context(), bench, "generate", "-kind", fixture, "-out", path))
	return path
}

func longTest(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("full-size M21 fixture")
	}
}

func TestTUIReplay(t *testing.T) {
	longTest(t)
	if !*historyBudgets {
		t.Skip("run separately with -args -" + historyBudgetsFlag)
	}
	cmd := exec.CommandContext(t.Context(), "go", "test", "-run", "^$", "-bench", "^BenchmarkReplayKeyP95$", "-benchtime=4096x", "-benchmem", "-count=1", "./internal/tui")
	cmd.Dir = sourceRoot
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	run(t, cmd)
}

const firstPageLimit = time.Second
