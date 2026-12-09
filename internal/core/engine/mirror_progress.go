package engine

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func (e *Engine) newMirrorTracker(f *mirrorFile, skip transcript.Skip) *transcript.Tracker {
	t := transcript.NewTracker(f.src.ThreadID, f.src.Offset, f.src.Line, skip)
	t.StableFallbackIDs()
	t.HelperProgressByClient(func(client, turn string) bool {
		if f.ownershipErr != nil {
			return false
		}
		id, err := e.progressOwner(client, turn, e.st.TranscriptProgressTurn)
		f.ownershipErr = err
		return id != 0
	})
	return t
}

func (e *Engine) progressOwner(client, native string, lookup func(string, string) (int64, error)) (int64, error) {
	if client == "" {
		client = native
	}
	e.mirror.mu.Lock()
	local := e.mirror.progressTurns[native]
	if local == 0 {
		local = e.mirror.progressClients[client]
	}
	e.mirror.mu.Unlock()
	if local == 0 && (client != "" || native != "") {
		var err error
		stable, _, _ := strings.Cut(client, ":attempt:")
		local, err = lookup(stable, native)
		if err != nil {
			return 0, err
		}
	}
	if local != 0 && native != "" {
		e.mirror.mu.Lock()
		rememberProgressOwner(e.mirror.progressTurns, native, local)
		e.mirror.mu.Unlock()
	}
	return local, nil
}

func rememberProgressOwner(owners map[string]int64, key string, id int64) {
	if _, seen := owners[key]; !seen && len(owners) >= mirrorOwnerCache {
		clear(owners)
	}
	owners[key] = id
}

// thread/start can create a rollout before its binding callback runs. An
// exec-origin source discovered in that interval was ignored intentionally;
// reconsider only that thread's known path after binding, without a disk walk.
func (e *Engine) reconsiderBoundSources(ctx context.Context) {
	e.mirror.mu.Lock()
	threads := e.mirror.bound
	e.mirror.bound = nil
	var paths []string
	for _, id := range threads {
		if target, ok := transcript.ParsePiThreadID(id); ok {
			if _, tracked := e.mirror.files[target.Path]; !tracked {
				paths = append(paths, target.Path)
			}
			continue
		}
		for path, state := range e.mirror.known {
			if state == store.SrcIgnored && strings.HasSuffix(filepath.Base(path), "-"+id+".jsonl") {
				paths = append(paths, path)
			}
		}
	}
	e.mirror.mu.Unlock()
	for _, path := range paths {
		info, err := e.statFile(path)
		if err != nil {
			continue
		}
		e.newSession(ctx, transcript.Found{Path: path, Info: info}, false)
	}
}

// EOF is a fallback only for a failed/interrupted native producer. The usual
// completed path releases held output at its exact terminal source position.
func (e *Engine) settleProgressAtEOF(f *mirrorFile, info transcript.FileInfo, now time.Time) {
	e.mu.Lock()
	cs := e.convs[f.src.ConvID]
	active := cs != nil && cs.transcriptOpen
	e.mu.Unlock()
	if !active || now.Sub(info.MTime) < e.t.MirrorStat {
		return
	}
	rows, err := e.st.SettledProgressTurns(f.src.ConvID, ms(now.Add(-e.t.MirrorStat)))
	if err != nil || len(rows) == 0 {
		return
	}
	if err := e.update(func(tx *store.Tx) error {
		for _, tr := range rows {
			if err := tx.CompleteTranscriptProgress(tr.ID, tr.CodexTurnID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		e.logf("release interrupted output: %v", err)
		return
	}
	e.mu.Lock()
	if cs := e.convs[f.src.ConvID]; cs != nil {
		cs.transcriptOpen = false
	}
	e.mu.Unlock()
	e.wakeSender()
	e.wakeRunner(f.src.ConvID)
}
