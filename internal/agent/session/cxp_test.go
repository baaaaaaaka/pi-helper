package session

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The adapters keep the cxp assertions intact while using Pi's byte scanner
// and file identity. The reader's public API only accepts Pi JSONL.
type Line struct {
	Data     []byte
	Oversize bool
}

func Read(f *os.File, off, _ int64) ([]Line, int64, error) {
	input := bufio.NewReaderSize(f, readChunk)
	scan := lineScan{end: off}
	var lines []Line
	const maxSteps = MaxLine/readChunk + 16
	for i := 0; i < maxSteps; i++ {
		chunk, err := input.ReadSlice('\n')
		scan.append(chunk)
		switch {
		case err == nil:
			line := Line{Oversize: scan.oversize}
			if !scan.oversize {
				line.Data = scan.data
			}
			lines = append(lines, line)
			off, scan = scan.end, lineScan{end: scan.end}
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return lines, off, ignoreEOF(err)
		}
	}
	return nil, off, errors.New("fixture exceeds scan bound")
}

type cxpFileInfo struct {
	Inode, Size int64
}

func Stat(path string) (_ cxpFileInfo, err error) {
	f, err := os.Open(path)
	if err != nil {
		return cxpFileInfo{}, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := statOpen(f)
	return cxpFileInfo{Inode: info.physical.Inode, Size: info.size}, err
}

func Rewritten(info cxpFileInfo, offset, inode int64) bool {
	current := fileState{physical: Identity{Inode: info.Inode}, size: info.Size}
	previous := fileState{physical: Identity{Inode: inode}, size: offset}
	return current.invalidates(previous)
}

func writeLines(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "rollout-x.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadSkipsOversizeLines(t *testing.T) {
	big := strings.Repeat("x", MaxLine+10)
	p := writeLines(t, big+"\n", "ok\n")
	f, _ := os.Open(p)
	defer f.Close()
	lines, next, err := Read(f, 0, 0)
	if err != nil || len(lines) != 2 || !lines[0].Oversize || lines[0].Data != nil || string(lines[1].Data) != "ok" {
		t.Fatalf("lines %d err %v", len(lines), err)
	}
	if next != int64(len(big)+4) {
		t.Fatalf("next %d", next)
	}
}

// Review M8: Stat reports a file identity that changes when the rollout is
// replaced by rename (inode on Unix, file index on Windows), so a rewrite
// is detected even when the new file is not smaller.
func TestStatFileIDChangesWhenReplaced(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "r.jsonl")
	if err := os.WriteFile(p, []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(dir, "r.tmp")
	if err := os.WriteFile(tmp, []byte("a\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	b, err := Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if a.Inode == 0 || b.Inode == 0 || a.Inode == b.Inode {
		t.Fatalf("file ids %d, %d: want two different non-zero ids", a.Inode, b.Inode)
	}
	if !Rewritten(b, a.Size, a.Inode) {
		t.Fatal("replacement not detected as a rewrite")
	}
}
