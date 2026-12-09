//go:build !windows

package asr

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestStartProcPreservesPipeWaitBound(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 0")
	cmd.WaitDelay = time.Second
	p, err := startProc(cmd, terminateWithOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer p.release()
	if err := p.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if p.cmd.WaitDelay != cmd.WaitDelay {
		t.Fatalf("pipe wait bound = %v, want %v", p.cmd.WaitDelay, cmd.WaitDelay)
	}
}

func TestWaitClosesPipeHeldByIndependentProcessGroup(t *testing.T) {
	gate, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	defer release.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestASRPipeFixture$")
	cmd.Env = append(cmd.Environ(), "PIH_TEST_ASR_PIPE_FIXTURE=1")
	cmd.Stdin = gate
	cmd.Stdout = &boundedBuffer{max: 1024}
	cmd.WaitDelay = time.Millisecond
	p, err := startProc(cmd, terminateWithOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer p.release()
	if err := p.cmd.Wait(); !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("wait with inherited stdout open: %v", err)
	}
}

func TestASRPipeFixture(t *testing.T) {
	if os.Getenv("PIH_TEST_ASR_PIPE_FIXTURE") != "1" {
		return
	}
	worker := exec.Command("cat")
	worker.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	worker.Stdin, worker.Stdout = os.Stdin, os.Stdout
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	if err := worker.Process.Release(); err != nil {
		t.Fatal(err)
	}
}
