package perf

import (
	"crypto/sha256"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/history"
)

const (
	fixtureSessions = 100_000
	tightBudget     = 64 << 10
)

func TestHistoryAtScale(t *testing.T) {
	longTest(t)
	if raceEnabled {
		// Race instrumentation changes the latency of the full SQLite rebuild.
		args := []string{"test", "-race=false", "-v", "-count=1", "-run", "^TestHistoryAtScale$", "./e2e/perf"}
		if *historyBudgets {
			args = append(args, "-args", "-"+historyBudgetsFlag)
		}
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = sourceRoot
		cmd.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
		run(t, cmd)
		return
	}
	root := generate(t, buildBench(t), "L-INDEX")
	sessions := filepath.Join(root, "sessions")
	before := sessionDigest(t, sessions)
	cfg := history.Config{Root: sessions, CachePath: filepath.Join(root, "cache.sqlite")}
	t.Run("missing", func(t *testing.T) {
		rebuildIndex(t, cfg)
	})
	if *historyBudgets {
		t.Run("cached-first-frame", func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "tui.test")
			compile(t, binary, "test", "-c", "-o", binary, "./internal/tui")
			cmd := exec.CommandContext(t.Context(), "python3", filepath.Join(sourceRoot, "internal/tui/measure-first-frame.py"), binary, root)
			run(t, cmd)
		})
	}
	t.Run("corrupt", func(t *testing.T) {
		corrupt := cfg
		corrupt.CachePath = filepath.Join(t.TempDir(), "corrupt.sqlite")
		check(t, os.WriteFile(corrupt.CachePath, []byte("invalid SQLite cache"), 0600))
		rebuildIndex(t, corrupt)
	})
	t.Run("budget", func(t *testing.T) {
		cfg.Budget = tightBudget
		cfg.Report = func(err error) { t.Error(err) }
		checkTightBudget(t, cfg)
	})
	if after := sessionDigest(t, sessions); before != after {
		t.Fatal("index operations changed original session files")
	}
}

func rebuildIndex(t *testing.T, config history.Config) {
	t.Helper()
	catalog, err := history.NewCatalog(config)
	check(t, err)
	start := time.Now()
	var first time.Duration
	published := false
	projects, err := catalog.Initial(t.Context(), func(page []history.Project) {
		if len(page) > 0 {
			published = true
			first = time.Since(start)
		}
	})
	check(t, err)
	t.Logf("B-REC-1 recent page %s, full index %s", first, time.Since(start))
	count := 0
	for _, p := range projects {
		count += len(p.Sessions)
	}
	if !published || len(projects) != 100 || count != fixtureSessions {
		t.Errorf("recent page published=%t, %d/100 projects, %d/%d sessions", published, len(projects), count, fixtureSessions)
	}
	if *historyBudgets && first > firstPageLimit {
		t.Errorf("B-REC-1 recent page %s exceeds %s", first, firstPageLimit)
	}
}

func checkTightBudget(t *testing.T, cfg history.Config) {
	t.Helper()
	for start := 1; start <= 2; start++ {
		catalog, err := history.NewCatalog(cfg)
		check(t, err)
		now := time.Now()
		page, err := catalog.Recent(t.Context(), "")
		check(t, err)
		first := time.Since(now)
		if len(page) == 0 {
			t.Errorf("start %d did not return a recent page", start)
		}
		if *historyBudgets && first > firstPageLimit {
			t.Errorf("B-REC-1 start %d page %s exceeds %s", start, first, firstPageLimit)
		}
		rescanned := false
		projects, err := catalog.Initial(t.Context(), func([]history.Project) { rescanned = true })
		check(t, err)
		stat, err := os.Stat(cfg.CachePath)
		check(t, err)
		t.Logf("B-REC-1 start %d page %s, refresh %s, %d bytes, rediscovered=%t", start, first, time.Since(now), stat.Size(), rescanned)
		if len(projects) == 0 || stat.Size() > cfg.Budget || rescanned {
			t.Errorf("budget %d: %d projects, %d bytes, full discovery=%t", cfg.Budget, len(projects), stat.Size(), rescanned)
		}
	}
}

func sessionDigest(t *testing.T, root string) string {
	t.Helper()
	hash := sha256.New()
	var count int
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		count++
		_, err = io.WriteString(hash, path)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = hash.Write(content)
		return err
	})
	check(t, err)
	if count != fixtureSessions {
		t.Fatalf("L-INDEX has %d session files, want %d", count, fixtureSessions)
	}
	return string(hash.Sum(nil))
}
