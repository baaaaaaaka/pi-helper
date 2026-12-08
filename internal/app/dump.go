package app

import (
	"path/filepath"
	"runtime"
)

const (
	stackDumpName = "goroutines.txt"
	maxStackDump  = 2 << 20
)

func dumpGoroutines(dir string) error {
	const truncated = "\n[goroutine dump truncated]\n"
	buf := make([]byte, maxStackDump, maxStackDump+len(truncated))
	n := runtime.Stack(buf, true)
	if n == len(buf) {
		buf = append(buf, truncated...)
		return atomicFile(filepath.Join(dir, stackDumpName), buf)
	}
	return atomicFile(filepath.Join(dir, stackDumpName), buf[:n])
}
