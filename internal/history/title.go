package history

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	return "", false, nil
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

// A newline and short proofs at both ends let append refreshes keep the old
// title when the suffix contains no rename.
func appendTitleProof(path string, end int64) (_ string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	const prefixBytes, tailBytes = 4096, 256
	var prefix [prefixBytes]byte
	var tail [tailBytes]byte
	head := prefix[:min(end, prefixBytes)]
	last := tail[:min(end, tailBytes)]
	if len(last) == 0 {
		return "", nil
	}
	if _, err := f.ReadAt(last, end-int64(len(last))); err != nil {
		return "", err
	}
	if last[len(last)-1] != '\n' {
		return "", nil
	}
	if _, err := f.ReadAt(head, 0); err != nil {
		return "", err
	}
	identity, err := session.FileIdentity(f)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%d:%d:", identity.Device, identity.Inode)
	h.Write(head)
	h.Write(last)
	return hex.EncodeToString(h.Sum(nil)), nil
}

func appendedSummary(ctx context.Context, file candidate, old catalogRow) (catalogRow, bool, error) {
	if old.titleProof == "" || old.MessageCount != -1 || old.size >= file.stat.Size() {
		return catalogRow{}, false, nil
	}
	proof, err := appendTitleProof(file.path, old.size)
	if err != nil || proof != old.titleProof {
		return catalogRow{}, false, err
	}
	name, found, err := latestTitle(ctx, file.path, old.size, file.stat.Size())
	if err != nil {
		return catalogRow{}, false, err
	}
	if found {
		old.ThreadName = name
	}
	old.ModifiedAt, old.size, old.FileSize = file.stat.ModTime(), file.stat.Size(), file.stat.Size()
	old.titleProof, err = appendTitleProof(file.path, old.size)
	return old, true, err
}
