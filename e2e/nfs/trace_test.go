//go:build linux

package nfs

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type tracePhase string

const (
	standbyTrace  tracePhase = "standby"
	takeoverTrace tracePhase = "takeover"
	maxTraceLines            = 50_000
)

func TestDaemonTrace(t *testing.T) {
	dir := os.Getenv("PIH_NFS_TRACE_DIR")
	if dir == "" {
		t.Skip("NFS syscall trace entry point. Run e2e/nfs/run.sh.")
	}
	db := os.Getenv("PIH_NFS_OLD_DB")
	if !filepath.IsAbs(db) {
		t.Fatalf("invalid predecessor database path %q", db)
	}
	phase := tracePhase(os.Getenv("PIH_NFS_TRACE_PHASE"))
	var name string
	switch phase {
	case standbyTrace:
		name = "host-b-standby.trace"
	case takeoverTrace:
		name = "host-b.trace"
	default:
		t.Fatalf("unknown trace phase %q", phase)
	}
	f, err := os.Open(filepath.Join(dir, name))
	check(t, err)
	t.Cleanup(func() { check(t, f.Close()) })
	check(t, verifyStandbyTrace(f, db, phase))
	t.Logf("%s trace: predecessor files satisfy WAL isolation", phase)
}

func verifyStandbyTrace(r io.Reader, db string, phase tracePhase) error {
	s := bufio.NewScanner(r)
	readDB, readWAL := false, false
	for n := 0; s.Scan(); n++ {
		if n == maxTraceLines {
			return fmt.Errorf("strace exceeds %d lines", maxTraceLines)
		}
		line := s.Text()
		main := strings.Contains(line, strconv.Quote(db))
		wal := strings.Contains(line, strconv.Quote(db+"-wal"))
		if strings.Contains(line, strconv.Quote(db+"-shm")) {
			return fmt.Errorf("standby accessed predecessor shared memory: %s", line)
		}
		if !main && !wal {
			continue
		}
		if phase == standbyTrace || !strings.Contains(line, "O_RDONLY") {
			return fmt.Errorf("unexpected predecessor file open by standby: %s", line)
		}
		readDB = readDB || main
		readWAL = readWAL || wal
	}
	if err := s.Err(); err != nil {
		return err
	}
	if phase == takeoverTrace && (!readDB || !readWAL) {
		return fmt.Errorf("standby trace lacks predecessor snapshot reads (DB=%v WAL=%v)", readDB, readWAL)
	}
	return nil
}

func TestStandbyTraceValidation(t *testing.T) {
	const (
		db = "/share/core.sqlite"
		ok = "17 openat(AT_FDCWD, \"/share/core.sqlite\", O_RDONLY|O_CLOEXEC) = 8\n" +
			"17 openat(AT_FDCWD, \"/share/core.sqlite-wal\", O_RDONLY|O_CLOEXEC) = 9\n"
	)
	cases := []struct {
		name, trace string
		phase       tracePhase
		wantErr     bool
	}{
		{"snapshot only", ok, takeoverTrace, false},
		{"empty", "", takeoverTrace, true},
		{"standby quiet", "", standbyTrace, false},
		{"early", ok, standbyTrace, true},
		{"write open", strings.Replace(ok, "O_RDONLY", "O_RDWR", 1), takeoverTrace, true},
		{"foreign shm", ok + "17 openat(AT_FDCWD, \"/share/core.sqlite-shm\", O_RDONLY) = -1 ENOENT\n", takeoverTrace, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyStandbyTrace(strings.NewReader(tc.trace), db, tc.phase)
			if (err != nil) != tc.wantErr {
				t.Fatalf("trace validation: %v, want error %v", err, tc.wantErr)
			}
		})
	}
}
