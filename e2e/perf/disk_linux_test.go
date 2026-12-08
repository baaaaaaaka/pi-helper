package perf

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDiskFullWriteBarrier(t *testing.T) {
	longTest(t)
	node := os.Getenv("PIH_PERF_NODE")
	if node == "" {
		t.Skip("set PIH_PERF_NODE to a local Node >=22 that can run TypeScript")
	}
	script, err := filepath.Abs("disk-full.ts")
	check(t, err)
	// The mount is local to this process tree and unmounts on exit.
	cmd := exec.CommandContext(t.Context(), "unshare", "--user", "--map-root-user", "--mount",
		"--propagation", "private", "sh", "-c",
		"mount -t tmpfs -o size=2m,mode=700 tmpfs \"$1\" && exec \"$2\" --disable-warning=ExperimentalWarning \"$3\" \"$1\"",
		"pih-perf-enospc", t.TempDir(), node, script)
	run(t, cmd)
}
