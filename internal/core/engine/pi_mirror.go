package engine

import (
	"context"
	"errors"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
)

const piAnchorBatches = 512 << 10

func (e *Engine) mirrorReadBatch(ctx context.Context, f *mirrorFile, fh *os.File, info transcript.FileInfo) ([]transcript.Output, bool, error) {
	if _, pi := transcript.ParsePiThreadID(f.src.ThreadID); pi {
		out, err := f.tracker.ReadPi(ctx, f.src.Path, mirrorChunk)
		return out, f.tracker.Offset() < info.Size, err
	}
	var outs []transcript.Output
	var read int64
	records := 0
	for read < mirrorPassMax && records < mirrorRecordsMax {
		lines, next, err := transcript.ReadLimited(fh, f.tracker.Offset(), mirrorChunk, mirrorRecordsMax-records)
		if err != nil {
			return nil, false, err
		}
		if len(lines) == 0 {
			f.tracker.Advance(next)
			break
		}
		records += len(lines)
		outs = append(outs, f.tracker.Feed(lines)...)
		f.tracker.Advance(next)
		read += next - lines[0].Off
	}
	more := f.tracker.Offset() < info.Size && (read >= mirrorPassMax || records >= mirrorRecordsMax)
	return outs, more, nil
}

func findPiAnchor(ctx context.Context, path string, size int64, id string) (int64, int64, error) {
	reader, err := session.Open(path)
	if err != nil {
		return 0, 0, err
	}
	var off, line, seen, stalled int64
	for batch := 0; batch < piAnchorBatches && seen+stalled < size; batch++ {
		entries, cp, err := reader.Next(ctx, mirrorChunk)
		if err != nil {
			return 0, 0, err
		}
		for i, entry := range entries {
			if entry.End > size {
				break
			}
			if entry.ID == id {
				if off != 0 {
					return 0, 0, errAnchorDuplicate
				}
				off, line = entry.End, cp.Line-int64(len(entries)-i-1)
			}
		}
		if cp.Offset == seen {
			stalled += mirrorChunk
		} else {
			seen, stalled = cp.Offset, 0
		}
	}
	if off == 0 {
		return 0, 0, errAnchorMissing
	}
	if seen+stalled < size {
		return 0, 0, errors.New("Pi anchor scan did not reach the complete file boundary")
	}
	return off, line, nil
}
