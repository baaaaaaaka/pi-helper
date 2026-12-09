package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	piHistoryPasses     = 64 << 10
	piHistoryEntryLimit = 200_000
)

func (e *Engine) piHistoryRecords(ctx context.Context, c store.HistoryCheck, thread string, skip transcript.Skip) ([]historyRec, error) {
	tr := transcript.NewTracker(thread, c.From, c.FromLine, skip)
	var records []historyRec
	for pass := 0; pass < piHistoryPasses; pass++ {
		outputs, err := tr.ReadPi(ctx, c.Path, mirrorChunk)
		if err != nil {
			return nil, err
		}
		records, err = e.appendPiHistory(ctx, records, outputs, c.End)
		if err != nil {
			return nil, err
		}
		if tr.Offset() >= c.End {
			return records, nil
		}
	}
	return nil, errors.New("Pi history read exceeded its work limit")
}

func (e *Engine) appendPiHistory(ctx context.Context, records []historyRec, outputs []transcript.Output, end int64) ([]historyRec, error) {
	for _, o := range outputs {
		if o.End > end || (o.Kind != transcript.OutputPrompt && o.Kind != transcript.OutputFinal) {
			continue
		}
		prompt := o.Kind == transcript.OutputPrompt
		text, err := e.visibleText(ctx, o.Text, !prompt)
		if err != nil {
			return nil, err
		}
		if len(records) >= piHistoryEntryLimit {
			return nil, errors.New("Pi history exceeded its record limit")
		}
		records = append(records, historyRec{prompt: prompt, text: text, end: o.End, at: o.Time})
	}
	return records, nil
}

// The Pi adapter has already written the fork's selected ancestor chain.
func (e *Engine) forkPreparePi(child Forked) (p forkPrep) {
	if child.Path == "" {
		return p
	}
	meta, err := transcript.ReadMeta(child.Path)
	if err != nil || meta.ID != child.ThreadID {
		return forkPrep{err: fmt.Errorf("Pi fork history %s: unexpected child identity: %v", filepath.Base(child.Path), err)}
	}
	info, err := e.statFile(child.Path)
	if err != nil {
		return forkPrep{err: err}
	}
	p.child = store.TranscriptSource{Path: meta.Path, ThreadID: child.ThreadID, State: store.SrcTracking,
		Offset: info.Size, Size: info.Size, MTime: ms(info.MTime), Inode: info.Inode}
	if dir := e.forkDir(); dir != "" {
		dst := filepath.Join(dir, fmt.Sprintf("%x.jsonl", sha256.Sum256([]byte(child.ThreadID))))
		if err := copyPrefix(meta.Path, dst, info.Size); err != nil {
			return forkPrep{err: fmt.Errorf("Pi fork history: %w", err)}
		}
		p.snapshot = dst
	}
	return p
}
