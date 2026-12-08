package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const (
	piUsageBatch      = 1 << 20
	piUsageMaxBatches = 200_000
	piUsageMaxRecords = 200_000
	piUsageMaxBytes   = 512 << 20
)

type piUsageRecord struct {
	id, model, effort string
	tokens            TokenUsage
	cost              float64
}

type piUsageFile struct {
	meta    SessionMeta
	records []piUsageRecord
	ids     map[string]struct{}
	err     error
}

func PiUsage(ctx context.Context, root string, chats [][]string) ([]ChatUsage, error) {
	children := map[string][]SessionMeta{}
	found, err := Walk(root)
	if err != nil {
		return nil, err
	}
	for _, f := range found {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		meta, err := piUsageMeta(f.Path)
		if err == nil && meta.ForkedFrom != "" {
			parent := meta.ForkedFrom
			children[parent] = append(children[parent], meta)
		}
	}
	out := make([]ChatUsage, len(chats))
	files := map[string]*piUsageFile{}
	for i, threads := range chats {
		out[i] = piChatUsage(ctx, dedupe(threads), children, files)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func piChatUsage(ctx context.Context, threads []string, children map[string][]SessionMeta, files map[string]*piUsageFile) ChatUsage {
	var out ChatUsage
	seen := make(map[string]bool, len(threads))
	queue := make([]string, 0, len(threads))
	for _, thread := range threads {
		id, ok := ParsePiThreadID(thread)
		if !ok {
			continue
		}
		seen[id.Path] = true
		queue = append(queue, id.Path)
		f := loadPiUsage(ctx, files, id.Path)
		if errors.Is(f.err, os.ErrNotExist) {
			out.Missing = append(out.Missing, thread)
			continue
		}
		if f.err == nil && f.meta.HeaderID != id.HeaderID {
			out.Main = append(out.Main, RolloutUsage{Err: errors.New("bound Pi session header changed")})
			continue
		}
		out.Main = append(out.Main, piRolloutUsage(ctx, f, files))
	}
	for i := 0; i < len(queue) && ctx.Err() == nil; i++ {
		for _, meta := range children[queue[i]] {
			if seen[meta.Path] {
				continue
			}
			seen[meta.Path] = true
			queue = append(queue, meta.Path)
			out.Subagents = append(out.Subagents, piRolloutUsage(ctx, loadPiUsage(ctx, files, meta.Path), files))
		}
	}
	return out
}

func piUsageMeta(path string) (SessionMeta, error) {
	meta, err := ReadMeta(path)
	if err != nil || meta.ForkedFrom == "" {
		return meta, err
	}
	parent := meta.ForkedFrom
	if !filepath.IsAbs(parent) {
		parent = filepath.Join(filepath.Dir(meta.Path), parent)
	}
	if canonical, err := filepath.EvalSymlinks(parent); err == nil {
		parent = canonical
	}
	meta.ForkedFrom = filepath.Clean(parent)
	return meta, nil
}

func loadPiUsage(ctx context.Context, files map[string]*piUsageFile, path string) *piUsageFile {
	if f := files[path]; f != nil {
		return f
	}
	meta, err := piUsageMeta(path)
	f := &piUsageFile{meta: meta, err: err}
	files[path] = f
	if err == nil {
		f.err = f.read(ctx)
	}
	return f
}

func (f *piUsageFile) read(ctx context.Context) error {
	reader, err := session.Open(f.meta.Path)
	if err != nil {
		return err
	}
	info, err := Stat(f.meta.Path)
	if err != nil {
		return err
	}
	if info.Size > piUsageMaxBytes {
		return errors.New("Pi usage exceeds transcript byte limit")
	}
	f.ids = make(map[string]struct{})
	var offset, stalled int64
	var level string
	for i := 0; i < piUsageMaxBatches && offset+stalled < info.Size; i++ {
		entries, cp, err := reader.Next(ctx, piUsageBatch)
		if err != nil {
			return err
		}
		if cp.Identity.HeaderID != f.meta.HeaderID || cp.Offset < offset {
			return errors.New("Pi session changed during usage read")
		}
		if err := f.collect(entries, info.Size, &level); err != nil {
			return err
		}
		if cp.Offset == offset {
			stalled += piUsageBatch
		} else {
			offset, stalled = cp.Offset, 0
		}
	}
	if offset+stalled < info.Size {
		return errors.New("Pi usage exceeds transcript scan limit")
	}
	return nil
}

func (f *piUsageFile) collect(entries []session.Entry, end int64, level *string) error {
	for _, entry := range entries {
		if entry.End > end {
			break
		}
		if len(f.ids) >= piUsageMaxRecords {
			return errors.New("Pi usage exceeds transcript entry limit")
		}
		if _, seen := f.ids[entry.ID]; seen {
			continue
		}
		f.ids[entry.ID] = struct{}{}
		if entry.Oversize || (entry.Type != "message" && entry.Type != "thinking_level_change") {
			continue
		}
		var row piUsageRow
		if err := json.Unmarshal(entry.Raw, &row); err != nil {
			return fmt.Errorf("Pi usage entry %s: %w", entry.ID, err)
		}
		if entry.Type == "thinking_level_change" {
			*level = row.ThinkingLevel
		} else if row.Message.Role == "assistant" {
			if rec := row.usage(entry.ID, *level); rec.tokens.HasTokens() || rec.cost > 0 {
				f.records = append(f.records, rec)
			}
		}
	}
	return nil
}

type piUsageRow struct {
	ThinkingLevel string
	Message       struct {
		Role, Provider, Model string
		Usage                 struct {
			Input, Output, CacheRead, CacheWrite, TotalTokens int64
			Cost                                              struct{ Total float64 }
		}
	}
}

func (r piUsageRow) usage(id, effort string) piUsageRecord {
	m := r.Message
	u := m.Usage
	in, _ := satAdd(u.Input, u.CacheRead)
	in, _ = satAdd(in, u.CacheWrite)
	model := "unknown"
	if m.Provider != "" && m.Model != "" {
		model = m.Provider + "/" + m.Model
	}
	tokens := TokenUsage{Input: in, Output: u.Output, Cached: u.CacheRead, CacheWrite: u.CacheWrite, Total: u.TotalTokens}
	tokens.Total = tokens.EffectiveTotal()
	return piUsageRecord{id: id, model: model, effort: effort, tokens: tokens, cost: u.Cost.Total}
}

func piRolloutUsage(ctx context.Context, f *piUsageFile, files map[string]*piUsageFile) RolloutUsage {
	out := RolloutUsage{Path: f.meta.Path, Thread: f.meta.ID, Title: f.meta.HeaderID, Err: f.err}
	if f.err != nil {
		return out
	}
	var inherited map[string]struct{}
	if path := f.meta.ForkedFrom; path != "" {
		parent := loadPiUsage(ctx, files, path)
		if parent.err != nil {
			out.Problem = "immediate parent transcript could not be read"
		} else {
			inherited = parent.ids
			out.Fork = true
		}
	}
	out.Stats = piTokenStats(f.records, inherited)
	return out
}

func piTokenStats(records []piUsageRecord, inherited map[string]struct{}) TokenStats {
	out := TokenStats{Source: "Pi assistant usage", NativePi: true}
	models := map[groupKey]TokenUsage{}
	for _, record := range records {
		if _, copied := inherited[record.id]; copied {
			continue
		}
		out.UsageEvents++
		out.Info.Last, out.LastModel = record.tokens, record.model
		var overflow bool
		out.Info.Total, overflow = AddUsage(out.Info.Total, record.tokens)
		out.Overflow = out.Overflow || overflow
		out.Cost += record.cost
		k := groupKey{Model: record.model, Effort: unknownIfEmpty(record.effort)}
		models[k], _ = AddUsage(models[k], record.tokens)
	}
	out.Models = modelView(models)
	return out
}
