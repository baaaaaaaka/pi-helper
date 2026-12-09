package nodecache

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const cacheProbe = `import { getCompileCacheDir } from "node:module";
import { pathToFileURL } from "node:url";
await import(pathToFileURL(process.argv[1]));
console.log(getCompileCacheDir() ?? "disabled");
console.log(process.env.NODE_OPTIONS ?? "");`

func TestOnlyProxyAgentWarningIsSuppressed(t *testing.T) {
	node, entry := fixture(t)
	const script = `process.emitWarning("EnvHttpProxyAgent is experimental", { code: "UNDICI-EHPA" });
process.emitWarning("keep this warning", { code: "PIH_TEST_WARNING" });`
	cmd := exec.CommandContext(t.Context(), node, "--eval", script)
	Set(cmd, t.TempDir(), entry)
	got, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(got), "UNDICI-EHPA") || !strings.Contains(string(got), "[PIH_TEST_WARNING]") {
		t.Fatalf("node: %v\n%s", err, got)
	}
}

func TestCompileCacheSharesOnlyTheSameVersion(t *testing.T) {
	node, entry := fixture(t)
	root := t.TempDir()
	t.Setenv("NODE_OPTIONS", "--no-warnings")
	writeVersion(t, entry, "1.8.0")
	first := probe(t, node, entry, root)
	if !strings.HasPrefix(first, Root(root)+string(filepath.Separator)) {
		t.Fatalf("cache directory = %q", first)
	}
	files, err := os.ReadDir(first)
	if err != nil || len(files) == 0 {
		t.Fatalf("Node wrote %d cache files: %v", len(files), err)
	}
	if second := probe(t, node, entry, root); second != first {
		t.Fatalf("same version used %q and %q", first, second)
	}
	writeVersion(t, entry, "1.8.1")
	if next := probe(t, node, entry, root); filepath.Dir(next) == filepath.Dir(first) {
		t.Fatalf("different Pi releases reused namespace %q", next)
	}
}

func TestCompileCacheTrimsOversizedBytecode(t *testing.T) {
	node, entry := fixture(t)
	root := t.TempDir()
	dir := probe(t, node, entry, root)
	if !filepath.IsAbs(dir) {
		t.Fatalf("cache directory = %q", dir)
	}
	const limit = 64 << 20
	file := filepath.Join(dir, "cafecafe")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(file, limit+1); err != nil {
		t.Fatal(err)
	}
	probe(t, node, entry, root)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("over-budget cache file remains: %v", err)
	}
}

func TestCompileCacheIsOptional(t *testing.T) {
	node, entry := fixture(t)
	t.Run("disabled", func(t *testing.T) {
		t.Setenv("NODE_DISABLE_COMPILE_CACHE", "1")
		root := t.TempDir()
		if got := probe(t, node, entry, root); got != "disabled" {
			t.Fatalf("cache directory = %q", got)
		}
		if _, err := os.Stat(Root(root)); !os.IsNotExist(err) {
			t.Fatalf("disabled cache created a directory: %v", err)
		}
	})
	t.Run("unavailable", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(Root(root), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if got := probe(t, node, entry, root); got != "disabled" {
			t.Fatalf("cache directory = %q", got)
		}
	})
}

func fixture(t *testing.T) (string, string) {
	t.Helper()
	node := node22(t)
	t.Setenv("NODE_COMPILE_CACHE", "")
	t.Setenv("NODE_DISABLE_COMPILE_CACHE", "")
	t.Setenv("NODE_OPTIONS", "")
	dist := filepath.Join(t.TempDir(), "dist")
	if err := os.Mkdir(dist, 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dist, "index.mjs")
	if err := os.WriteFile(entry, []byte("export const pi = 'fixture';\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return node, entry
}

func node22(t testing.TB) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires Node 22 or later")
	}
	out, err := exec.Command(node, "--version").Output()
	if err != nil {
		t.Fatal(err)
	}
	major, rest, _ := strings.Cut(strings.TrimPrefix(string(out), "v"), ".")
	minor, _, _ := strings.Cut(rest, ".")
	n, _ := strconv.Atoi(major)
	m, _ := strconv.Atoi(minor)
	if n < 22 || n == 22 && m < 19 {
		t.Skip("requires Node 22.19 or later")
	}
	return node
}

func writeVersion(t *testing.T, entry, version string) {
	t.Helper()
	manifest := filepath.Join(filepath.Dir(filepath.Dir(entry)), "package.json")
	data := []byte(`{"name":"@earendil-works/pi-coding-agent","version":"` + version + `"}`)
	if err := os.WriteFile(manifest, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func launch(ctx context.Context, node, entry, root string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, node, PiGCFlag, "--input-type=module", "--eval", cacheProbe, entry)
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(value string) bool {
		return value == "NODE_DISABLE_COMPILE_CACHE=" || value == "NODE_COMPILE_CACHE="
	})
	if root != "" {
		Set(cmd, root, entry)
	}
	return cmd
}

func probe(t *testing.T, node, entry, root string) string {
	t.Helper()
	cmd := launch(t.Context(), node, entry, root)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Logf("Node stderr: %s", exit.Stderr)
		}
		t.Fatal(err)
	}
	got, opts, ok := strings.Cut(string(out), "\n")
	if !ok || strings.TrimSuffix(opts, "\n") != os.Getenv("NODE_OPTIONS") {
		t.Fatalf("unexpected Node output: %q", out)
	}
	return got
}

func BenchmarkPiImport(b *testing.B) {
	entry := os.Getenv("PIH_PI_ENTRY")
	if entry == "" {
		b.Skip("set PIH_PI_ENTRY inside the offline test container")
	}
	node := node22(b)
	b.Setenv("NODE_OPTIONS", "")
	b.Setenv("NODE_COMPILE_CACHE", "")
	for _, mode := range []string{"disabled", "warm"} {
		b.Run(mode, func(b *testing.B) {
			var root string
			b.Setenv("NODE_DISABLE_COMPILE_CACHE", "1")
			if mode == "warm" {
				root = b.TempDir()
				b.Setenv("NODE_DISABLE_COMPILE_CACHE", "")
				if out, err := launch(b.Context(), node, entry, root).CombinedOutput(); err != nil {
					b.Fatalf("prime cache: %v (%s)", err, out)
				}
			}
			var cpu time.Duration
			for b.Loop() {
				cmd := launch(b.Context(), node, entry, root)
				if out, err := cmd.CombinedOutput(); err != nil {
					b.Fatalf("import Pi: %v (%s)", err, out)
				}
				cpu += cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
			}
			b.ReportMetric(float64(cpu.Microseconds())/float64(b.N), "cpu-us/op")
		})
	}
}

func BenchmarkPiEgressPreload(b *testing.B) {
	entry := os.Getenv("PIH_PI_ENTRY")
	if entry == "" {
		b.Skip("set PIH_PI_ENTRY inside the offline test container")
	}
	node := node22(b)
	b.Setenv("PIH_COMPILE_CACHE_ROOT", b.TempDir())
	b.Setenv("PIH_CONNECT_PROXY", "http://127.0.0.1:1")
	b.Setenv("PIH_PROVIDER_POLICIES", "[]")
	b.Setenv("NODE_OPTIONS", "")
	b.Setenv("NODE_DISABLE_COMPILE_CACHE", "")
	b.Setenv("NODE_COMPILE_CACHE", "")
	run := func() time.Duration {
		cmd := exec.CommandContext(b.Context(), node, PiGCFlag, "--import", "./src/egress-preload.ts", "--eval", "")
		cmd.Env = slices.DeleteFunc(cmd.Environ(), func(value string) bool {
			return value == "NODE_DISABLE_COMPILE_CACHE=" || value == "NODE_COMPILE_CACHE="
		})
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("preload Pi egress: %v (%s)", err, out)
		}
		return cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	}
	run()
	var cpu time.Duration
	for b.Loop() {
		cpu += run()
	}
	b.ReportMetric(float64(cpu.Microseconds())/float64(b.N), "cpu-us/op")
}

func TestCompileCacheTrimsExcessBuckets(t *testing.T) {
	node, entry := fixture(t)
	root := t.TempDir()
	probe(t, node, entry, root)
	for i := range 65 {
		name := strings.Repeat("0", 22) + strconv.FormatInt(int64(i/16), 16) + strconv.FormatInt(int64(i%16), 16)
		if err := os.Mkdir(filepath.Join(Root(root), name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	probe(t, node, entry, root)
	entries, err := os.ReadDir(Root(root))
	if err != nil || len(entries) > 16 {
		t.Fatalf("retained %d cache buckets: %v", len(entries), err)
	}
}
