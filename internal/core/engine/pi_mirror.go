package engine

import (
	"context"
	"errors"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
)

const piAnchorBatches = 512 << 10

func (e *Engine) readPiMirrorBatch(ctx context.Context, f *mirrorFile, info transcript.FileInfo) ([]transcript.Output, error) {
	before, _ := f.tracker.PiReadOffset()
	out, err := f.tracker.ReadPi(ctx, f.src.Path, mirrorPassMax)
	if err != nil {
		return nil, err
	}
	after, _ := f.tracker.PiReadOffset()
	if before == after && info == f.info {
		// A read of the same snapshot that completed no line consumed its
		// byte budget or reached EOF. Keep a lower bound on the scan position.
		f.piScanEnd = min(info.Size, max(after, f.piScanEnd)+mirrorPassMax)
	} else {
		f.piScanEnd = after
	}
	if f.historyKind == importFork && f.historyEnd > 0 && after >= f.historyEnd {
		out = append(out, f.tracker.FinishPiFork(f.historyEnd)...)
	}
	if after >= info.Size && info.MTime.Before(e.mirror.startedAt) {
		out = append(out, f.tracker.Settle()...)
	}
	return out, nil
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
