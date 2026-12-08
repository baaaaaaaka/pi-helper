package perf

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const traceWriteCalls = "write,writev,pwrite64,pwritev,pwritev2"
const maxTraceLines = 1_000_000

type writes struct{ Calls, Bytes int64 }
type diskWrites struct{ Business, Lease, Snapshot, Other writes }

func traceDaemon(t *testing.T, pid int, anchor string, env *harness.Env) {
	t.Helper()
	dir := t.TempDir()
	stderr, err := os.Create(filepath.Join(dir, "attach"))
	check(t, err)
	defer func() { check(t, stderr.Close()) }()
	cmd := exec.Command("strace", "-ff", "-yy", "-e", "trace="+traceWriteCalls, "-o", filepath.Join(dir, "writes"), "-p", strconv.Itoa(pid))
	cmd.Stderr = stderr
	check(t, cmd.Start())
	done := make(chan struct{})
	var traceErr error
	go func() {
		traceErr = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
	})
	waitTrace(t, cmd, stderr.Name(), done)
	timer := time.NewTimer(measurementWindow())
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-done:
		t.Fatalf("strace exited before the measurement: %v", traceErr)
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	check(t, cmd.Process.Signal(syscall.SIGINT))
	<-done
	check(t, traceDetachError(traceErr))
	got := readTrace(t, dir, anchor, filepath.Join(env.Vars["XDG_RUNTIME_DIR"], "pih"))
	t.Logf("B-IO-1 writes, calls/bytes: business=%+v lease=%+v snapshot=%+v other=%+v", got.Business, got.Lease, got.Snapshot, got.Other)
	if got.Business.Calls != 0 || got.Lease.Calls == 0 || got.Snapshot.Calls == 0 || got.Other.Calls != 0 {
		t.Fatalf("B-IO-1 idle write attribution failed: %+v", got)
	}
}

func traceDetachError(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() && status.Signal() == syscall.SIGINT {
			return nil
		}
	}
	return err
}

func waitTrace(t *testing.T, cmd *exec.Cmd, log string, done <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), daemonStartupLimit)
	defer cancel()
	tick := time.NewTicker(engineProbeInterval)
	defer tick.Stop()
	for range daemonStartupLimit / engineProbeInterval {
		data, err := os.ReadFile(log)
		check(t, err)
		if strings.Contains(string(data), " attached") {
			return
		}
		select {
		case <-done:
			data, err := os.ReadFile(log)
			check(t, err)
			t.Fatalf("strace did not attach: %s", data)
		case <-ctx.Done():
			t.Fatalf("strace %d did not attach: %s", cmd.Process.Pid, data)
		case <-tick.C:
		}
	}
	t.Fatal("strace attach timed out")
}

func readTrace(t *testing.T, dir, anchor, runtime string) diskWrites {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "writes.*"))
	check(t, err)
	if len(paths) == 0 {
		t.Fatal("missing strace output")
	}
	var w diskWrites
	for _, path := range paths {
		check(t, readTraceFile(path, anchor, runtime, &w))
	}
	return w
}

func readTraceFile(path, anchor, runtime string, counts *diskWrites) (err error) {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	s := bufio.NewScanner(f)
	for range maxTraceLines {
		if !s.Scan() {
			return s.Err()
		}
		p, n, err := traceWrite(s.Text())
		if err != nil {
			return err
		}
		if p == "" {
			continue
		}
		w := counts.bucket(p, anchor, runtime)
		w.Calls++
		w.Bytes += n
	}
	return fmt.Errorf("trace file exceeds line limit: %s", path)
}

func traceWrite(line string) (string, int64, error) {
	_, args, ok := strings.Cut(line, "(")
	if !ok {
		return "", 0, nil
	}
	fd, _, _ := strings.Cut(args, ",")
	_, path, ok := strings.Cut(fd, "</")
	if !ok {
		return "", 0, nil
	}
	if !strings.HasSuffix(path, ">") {
		return "", 0, fmt.Errorf("unrecognized file destination: %s", fd)
	}
	i := strings.LastIndex(line, " = ")
	if i == -1 {
		return "", 0, fmt.Errorf("missing traced write result: %s", line)
	}
	raw, _, _ := strings.Cut(line[i+3:], " ")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return "", 0, fmt.Errorf("failed traced write: %s", line)
	}
	return "/" + strings.TrimSuffix(path, ">"), n, nil
}

func (w *diskWrites) bucket(path, anchor, runtime string) *writes {
	domain, folder, name := filepath.Dir(anchor), filepath.Dir(path), filepath.Base(path)
	switch {
	case folder == domain && (strings.HasPrefix(name, "core.sqlite") || strings.HasPrefix(name, "core.g") || strings.HasPrefix(name, "exchange.sqlite")):
		return &w.Business
	case folder == domain && strings.HasPrefix(name, "core.lease"):
		return &w.Lease
	case (folder == domain || folder == runtime) && strings.HasPrefix(name, ".pih-"):
		return &w.Snapshot
	default:
		return &w.Other
	}
}

func TestDaemonTraceAttribution(t *testing.T) {
	var got diskWrites
	for _, line := range []string{
		"pwrite64(4</home/team/core.sqlite-wal>, \"data\", 4, 0) = 4",
		"pwrite64(4</home/team/core.lease>, \"data\", 4, 0) = 2",
		"write(4</run/pih/.pih-123>, \"data\", 4) = 4",
		"write(2<pipe:[123]>, \"text\", 4) = 4",
		"write(7</tmp/other>, \"data\", 4) = 4",
	} {
		path, size, err := traceWrite(line)
		check(t, err)
		if path != "" {
			w := got.bucket(path, "/home/team/core.sqlite", "/run/pih")
			w.Calls++
			w.Bytes += size
		}
	}
	if want := (diskWrites{writes{1, 4}, writes{1, 2}, writes{1, 4}, writes{1, 4}}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
