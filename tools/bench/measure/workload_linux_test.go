//go:build linux

package main

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const (
	workBytes     = 1 << 20
	workCPU       = 50 * time.Millisecond
	maxWorkRounds = 4096
)

func TestMeasureKnownWorkload(t *testing.T) {
	cmd := workloadCommand(t, "parent", filepath.Join(t.TempDir(), "output"))
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := input.Close(); err != nil {
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	output := bufio.NewReader(stdout)
	readBarrier(t, output, "ready\n")
	s := treeSampler{fs: procFS{"/proc", uint64(os.Getpagesize())}, pid: cmd.Process.Pid}
	first, err := s.read()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(input, "\n"); err != nil {
		t.Fatal(err)
	}
	readBarrier(t, output, "done\n")
	last, err := s.read()
	if err != nil {
		t.Fatal(err)
	}
	delta, err := last.counters.delta(first.counters)
	if err != nil {
		t.Fatal(err)
	}
	if delta.ticks < 4 || last.rssBytes < workBytes || delta.writeChars < workBytes ||
		delta.readChars < workBytes || delta.writes < 2 {
		t.Fatalf("known grandchild workload: delta=%+v rss=%d", delta, last.rssBytes)
	}
	if _, err := io.WriteString(input, "\n"); err != nil {
		t.Fatal(err)
	}
	readBarrier(t, output, "reaped\n")
	reaped, err := s.read()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reaped.counters.delta(last.counters); err != nil {
		t.Fatalf("reaping lost counters: %v", err)
	}
}

func readBarrier(t *testing.T, r *bufio.Reader, want string) {
	t.Helper()
	got, err := r.ReadSlice('\n')
	if err != nil || string(got) != want {
		t.Fatalf("barrier: got %q, want %q (%v)", got, want, err)
	}
}

func workloadCommand(t *testing.T, role, path string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestMeasureWorkloadHelper$", "--", role, path)
	cmd.Stderr = os.Stderr
	return cmd
}

func TestMeasureWorkloadHelper(t *testing.T) {
	if len(os.Args) != 5 || os.Args[2] != "--" {
		return
	}
	if os.Args[3] == "parent" {
		cmd := workloadCommand(t, "worker", os.Args[4])
		cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		barrier(t, "reaped")
		return
	}
	barrier(t, "ready")
	buf := make([]byte, workBytes)
	burnCPU(t, buf)
	if err := os.WriteFile(os.Args[4], buf, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(os.Args[4]); err != nil {
		t.Fatal(err)
	}
	barrier(t, "done")
	os.Exit(0)
}

func barrier(t *testing.T, mark string) {
	t.Helper()
	if _, err := fmt.Fprintln(os.Stdout, mark); err != nil {
		t.Fatal(err)
	}
	b := [1]byte{}
	_, err := io.ReadFull(os.Stdin, b[:])
	if err != nil && !(err == io.EOF && mark != "ready") {
		t.Fatal(err)
	}
}

func burnCPU(t *testing.T, buf []byte) {
	t.Helper()
	start := usedCPU(t)
	for range maxWorkRounds {
		digest := sha256.Sum256(buf)
		copy(buf, digest[:])
		if usedCPU(t)-start >= workCPU {
			return
		}
	}
	t.Fatal("CPU workload reached its iteration limit")
}

func usedCPU(t *testing.T) time.Duration {
	t.Helper()
	var r syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r); err != nil {
		t.Fatal(err)
	}
	return time.Duration(r.Utime.Nano() + r.Stime.Nano())
}
