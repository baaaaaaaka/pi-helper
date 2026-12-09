package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const (
	titleScanBlock  = 256 << 10
	titleScanBlocks = 16 << 30 / titleScanBlock
	piRenamePrefix  = `{"type":"session_info",`
)

// Carry the record end across blocks so a rename can lie anywhere in the file.
func latestTitle(ctx context.Context, path string, from, end int64) (name string, found bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	buf := make([]byte, titleScanBlock)
	next := int64(-1)
	for high, n := end, 0; high > from && n < titleScanBlocks; n++ {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		low := max(from, high-titleScanBlock)
		block := buf[:high-low]
		if _, err := f.ReadAt(block, low); err != nil {
			return "", false, err
		}
		name, found, err := scanTitleBlock(f, block, from, low, &next)
		if err != nil || found {
			return name, found, err
		}
		high = low
		if high == from {
			return "", false, nil
		}
	}
	return "", false, errors.New("session exceeds title scan limit")
}

func scanTitleBlock(f io.ReaderAt, data []byte, from, low int64, next *int64) (string, bool, error) {
	for n := 0; n <= titleScanBlock; n++ {
		i := bytes.LastIndexByte(data, '\n')
		if i == -1 && low != from {
			break
		}
		start := low + int64(i+1)
		if end := *next; end > start {
			name, found, err := titleRecord(f, data[i+1:], start, end)
			if err != nil || found {
				return name, found, err
			}
		}
		if i == -1 {
			break
		}
		*next = start - 1
		data = data[:i]
	}
	return "", false, nil
}

func titleRecord(f io.ReaderAt, head []byte, start, end int64) (string, bool, error) {
	size := end - start
	if size <= int64(len(head)) {
		name, ok := titleFromLine(head[:size])
		return name, ok, nil
	}
	if size < int64(len(piRenamePrefix)) || size > session.MaxLine {
		return "", false, nil
	}
	var prefix [len(piRenamePrefix)]byte
	if copy(prefix[:], head) < len(prefix) {
		if _, err := f.ReadAt(prefix[:], start); err != nil {
			return "", false, err
		}
	}
	if string(prefix[:]) != piRenamePrefix {
		return "", false, nil
	}
	record := make([]byte, size)
	if _, err := f.ReadAt(record, start); err != nil {
		return "", false, err
	}
	name, ok := titleFromLine(record)
	return name, ok, nil
}

func titleFromLine(line []byte) (string, bool) {
	if !bytes.Contains(line, []byte(`"session_info"`)) {
		return "", false
	}
	var info struct{ Type, Name string }
	if json.Unmarshal(line, &info) == nil && info.Type == "session_info" {
		return clipText(info.Name, titleBytes), true
	}
	return "", false
}
