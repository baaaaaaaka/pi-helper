package perf

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	storeTraceEnv  = "PIH_PERF_TRACE_STORE"
	traceBegin     = "pih-perf-trace-begin"
	traceEnd       = "pih-perf-trace-end"
	traceMutations = "write,writev,pwrite64,pwritev,pwritev2,open,openat,openat2,creat,close,truncate,ftruncate,fallocate,fsync,fdatasync,syncfs,msync,unlink,unlinkat,rename,renameat,renameat2,link,linkat,symlink,symlinkat,mkdir,mkdirat,rmdir,chmod,fchmod,fchmodat,chown,fchown,lchown,fchownat,utime,utimes,futimesat,utimensat,setxattr,lsetxattr,fsetxattr,removexattr,lremovexattr,fremovexattr,copy_file_range,sendfile,splice"
)

func TestStoreReadOnlyAndSameValue(t *testing.T) {
	longTest(t)
	if dir := os.Getenv(storeTraceEnv); dir != "" {
		storeTraceWorkload(t, dir)
		return
	}
	strace, err := exec.LookPath("strace")
	if err != nil {
		t.Skip("strace required for B-IO-2 syscall attribution")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "syscalls")
	child, err := os.Executable()
	check(t, err)
	cmd := exec.CommandContext(t.Context(), strace, "-f", "-qq", "-yy", "-o", file, "-e", "trace=%file,"+traceMutations,
		child, "-test.run=^TestStoreReadOnlyAndSameValue$", "-test.count=1")
	cmd.Env = append(os.Environ(), storeTraceEnv+"="+dir)
	run(t, cmd)
	assertNoMutations(t, file)
}

func storeTraceWorkload(t *testing.T, dir string) {
	t.Helper()
	st, err := store.Open(filepath.Join(dir, "core.sqlite"))
	check(t, err)
	defer func() { check(t, st.Close()) }()
	_, err = st.Acquire(store.Ident{Host: "perf", PID: os.Getpid(), BootID: "fixture"})
	check(t, err)
	const key = store.MetaTurnKeyPrefix
	save := func(tx *store.Tx) error { return tx.SetMeta(key, "same value") }
	check(t, st.Update(save))
	_, _, err = st.Meta(key)
	check(t, err)
	_, err = fmt.Fprintln(os.Stderr, traceBegin)
	check(t, err)
	for range 128 {
		value, ok, err := st.Meta(key)
		check(t, err)
		if !ok || value != "same value" {
			t.Fatalf("store read: %q, exists=%v", value, ok)
		}
		check(t, st.Update(save))
	}
	_, err = fmt.Fprintln(os.Stderr, traceEnd)
	check(t, err)
}

func assertNoMutations(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	check(t, err)
	defer func() { check(t, f.Close()) }()
	lines := bufio.NewScanner(f)
	seenBegin, seenEnd := false, false
	for lines.Scan() {
		line := lines.Text()
		if strings.Contains(line, traceBegin) {
			seenBegin = true
		} else if strings.Contains(line, traceEnd) {
			seenEnd = true
			break
		} else if seenBegin && isMutation(line) {
			t.Errorf("B-IO-2 modification: %s", line)
		}
	}
	check(t, lines.Err())
	if !seenBegin || !seenEnd {
		t.Fatal("missing workload markers in syscall trace")
	}
	t.Log("B-IO-2 store component: 128 reads and 128 same-value saves traced")
}

func isMutation(line string) bool {
	_, call, _ := strings.Cut(strings.TrimSpace(line), " ")
	name, args, ok := strings.Cut(strings.TrimSpace(call), "(")
	if !ok {
		return false
	}
	switch name {
	case "open", "openat", "openat2":
		return strings.Contains(args, "O_CREAT") || strings.Contains(args, "O_TRUNC") || strings.Contains(args, "O_TMPFILE")
	case "close":
		return false
	case "write", "writev":
		return !strings.HasPrefix(args, "1<") && !strings.HasPrefix(args, "2<")
	default:
		return name == "fchmodat2" || strings.Contains(","+traceMutations+",", ","+name+",")
	}
}
