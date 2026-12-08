package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	procBatchSize       = 256
	maxProcBatches      = 512
	maxProcEntries      = procBatchSize * maxProcBatches
	maxProcRecord       = 8 << 10
	maxSnapshotAttempts = 3
	ioFieldCount        = 5
)

type procFS struct {
	root     string
	pageSize uint64
}

type procStat struct {
	pid, parent  int
	start, ticks uint64
	rssPages     uint64
	state        byte
}

type counters struct {
	ticks, readBytes, writeBytes, readChars, writeChars, writes uint64
}

type reading struct {
	counters
	rssBytes uint64
}

type treeSampler struct {
	fs      procFS
	pid     int
	initial procStat
}

func (s *treeSampler) read() (reading, error) {
	for range maxSnapshotAttempts {
		root, children, err := s.fs.scan(s.pid)
		if err != nil {
			return reading{}, err
		}
		if s.initial.pid != 0 && root.start != s.initial.start {
			return reading{}, fmt.Errorf("root PID %d was reused", s.pid)
		}
		s.initial = root
		r, err := s.fs.readTree(root, children)
		if !errors.Is(err, syscall.EAGAIN) {
			return r, err
		}
	}
	return reading{}, fmt.Errorf("process tree for PID %d changed during %d snapshot attempts", s.pid, maxSnapshotAttempts)
}

func (p procFS) scan(pid int) (_ procStat, _ map[int][]procStat, err error) {
	dir, err := os.Open(p.root)
	if err != nil {
		return procStat{}, nil, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	var root procStat
	children := make(map[int][]procStat)
	for range maxProcBatches {
		names, readErr := dir.Readdirnames(procBatchSize)
		for _, name := range names {
			id, parseErr := strconv.Atoi(name)
			if parseErr != nil || id < 1 {
				continue
			}
			stat, statErr := p.stat(id)
			if procGone(statErr) {
				continue
			}
			if statErr != nil {
				return procStat{}, nil, statErr
			}
			if id == pid {
				root = stat
			} else {
				children[stat.parent] = append(children[stat.parent], stat)
			}
		}
		if readErr == io.EOF {
			if root.pid == 0 || root.exited() {
				return procStat{}, nil, fmt.Errorf("root PID %d is no longer running", pid)
			}
			return root, children, nil
		}
		if readErr != nil {
			return procStat{}, nil, readErr
		}
	}
	return procStat{}, nil, fmt.Errorf("%s: process directory exceeds %d entries", p.root, maxProcEntries)
}

func (p procFS) readTree(root procStat, children map[int][]procStat) (reading, error) {
	var total reading
	// Read parents first. Once a child gets reaped, its counts roll up to
	// its parent. Revalidating each identity avoids counting both copies.
	queue := []procStat{root}
	for i := 0; i < len(queue) && i < maxProcEntries; i++ {
		s := queue[i]
		r, err := p.readProcess(s)
		if err != nil {
			return reading{}, err
		}
		total.ticks += r.ticks
		total.readBytes += r.readBytes
		total.writeBytes += r.writeBytes
		total.readChars += r.readChars
		total.writeChars += r.writeChars
		total.writes += r.writes
		total.rssBytes += r.rssBytes
		queue = append(queue, children[s.pid]...)
	}
	if len(queue) > maxProcEntries {
		return reading{}, fmt.Errorf("process tree exceeds %d entries", maxProcEntries)
	}
	return total, nil
}

func (p procFS) readProcess(prior procStat) (reading, error) {
	path := p.path(prior.pid, "io")
	data, ioErr := readProc(path)
	current, err := p.stat(prior.pid)
	if procGone(err) {
		return reading{}, syscall.EAGAIN
	}
	if err != nil {
		return reading{}, err
	}
	if current.start != prior.start || current.parent != prior.parent || (current.exited() && !prior.exited()) {
		return reading{}, syscall.EAGAIN
	}
	if ioErr != nil {
		return reading{}, ioErr
	}
	c, err := parseIO(data)
	if err != nil {
		return reading{}, fmt.Errorf("%s: %w", path, err)
	}
	c.ticks = current.ticks
	return reading{c, current.rssPages * p.pageSize}, nil
}

func (p procStat) exited() bool {
	return p.state == 'Z' || p.state == 'X'
}

func (p procFS) path(pid int, name string) string {
	return filepath.Join(p.root, strconv.Itoa(pid), name)
}

func (p procFS) stat(pid int) (procStat, error) {
	path := p.path(pid, "stat")
	data, err := readProc(path)
	if err != nil {
		return procStat{}, err
	}
	s, err := parseStat(pid, data)
	if err != nil {
		return procStat{}, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func procGone(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

func readProc(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxProcRecord+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	if len(data) > maxProcRecord {
		return "", fmt.Errorf("%s: proc record exceeds %d bytes", path, maxProcRecord)
	}
	return string(data), nil
}

func parseStat(pid int, text string) (procStat, error) {
	state, ok := linuxProcStateFromStat(text)
	if !ok {
		return procStat{}, errors.New("malformed proc stat")
	}
	// The fields start at state (field 3). The CPU counters include reaped
	// children, in the same way as /proc/<pid>/io.
	f := strings.Fields(text[strings.LastIndexByte(text, ')')+1:])
	if len(f) <= 21 {
		return procStat{}, errors.New("truncated proc stat")
	}
	parent, err := strconv.Atoi(f[1])
	if err != nil || parent < 0 {
		return procStat{}, fmt.Errorf("invalid parent PID %q", f[1])
	}
	s := procStat{pid: pid, parent: parent, state: state}
	for _, raw := range f[11:15] {
		ticks, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return procStat{}, err
		}
		s.ticks += ticks
	}
	s.start, err = strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return procStat{}, err
	}
	s.rssPages, err = strconv.ParseUint(f[21], 10, 64)
	return s, err
}

func parseIO(text string) (counters, error) {
	var c counters
	fieldCount := 0
	for line := range strings.SplitSeq(text, "\n") {
		key, raw, _ := strings.Cut(line, ":")
		var field *uint64
		switch key {
		case "rchar":
			field = &c.readChars
		case "wchar":
			field = &c.writeChars
		case "syscw":
			field = &c.writes
		case "read_bytes":
			field = &c.readBytes
		case "write_bytes":
			field = &c.writeBytes
		default:
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
		if err != nil {
			return counters{}, fmt.Errorf("%s: %w", key, err)
		}
		*field = n
		fieldCount++
	}
	if fieldCount != ioFieldCount {
		return counters{}, errors.New("incomplete proc io counters")
	}
	return c, nil
}

// From cxp origin/main, internal/proc/proc_unix.go.
func linuxProcStateFromStat(text string) (byte, bool) {
	end := strings.LastIndex(text, ")")
	if end < 0 || end+2 >= len(text) {
		return 0, false
	}
	return text[end+2], true
}
