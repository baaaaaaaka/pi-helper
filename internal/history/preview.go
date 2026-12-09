package history

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

type previewEntry struct {
	parent string
	body   Message
}

type previewTree struct {
	nodes map[string]previewEntry
	order []string
	bytes int
	head  int
	keys  int
}

type savedPreview struct {
	id   session.SessionID
	stat os.FileInfo
	cp   session.Checkpoint
	tree previewTree
}

func ReadSessionPreviewText(ctx context.Context, path string, maxMessages, maxLen int) (string, error) {
	return readPreview(ctx, session.SessionID{Path: path}, maxMessages, maxLen)
}

func readPreview(ctx context.Context, id session.SessionID, maxMessages, maxLen int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	st, err := os.Stat(id.Path)
	if err != nil {
		return "", err
	}
	state, err := scanPreview(ctx, id, st, savedPreview{})
	if err != nil {
		return "", err
	}
	return FormatPreviewMessages(state.tree.branch(maxMessages), maxLen), nil
}

func scanPreview(ctx context.Context, id session.SessionID, st os.FileInfo, previous savedPreview) (savedPreview, error) {
	state := previous
	if state.tree.nodes == nil {
		state = savedPreview{id: id, tree: previewTree{nodes: make(map[string]previewEntry)}}
	}
	r, err := session.Resume(id.Path, state.cp)
	if err != nil {
		return savedPreview{}, err
	}
	for i := 0; i < previewBatches; i++ {
		entries, cp, err := r.Next(ctx, previewChunk)
		if err != nil {
			return savedPreview{}, err
		}
		if r.Revision() != 0 {
			if previous.cp.Offset != 0 {
				return scanPreview(ctx, id, st, savedPreview{})
			}
			return savedPreview{}, errors.New("session changed during preview")
		}
		if id.HeaderID != "" && r.SessionID() != id {
			return savedPreview{}, fmt.Errorf("session identity changed: %s", id.Path)
		}
		if err := state.tree.add(entries); err != nil {
			return savedPreview{}, err
		}
		state.cp = cp
		if r.Scanned() >= st.Size() {
			state.stat = st
			return state, nil
		}
	}
	return savedPreview{}, errors.New("session exceeds preview scan limit")
}

func (t *previewTree) add(entries []session.Entry) error {
	for _, e := range entries {
		if len(t.order) == previewEntries {
			return errors.New("session exceeds preview entry limit")
		}
		if _, exists := t.nodes[e.ID]; exists {
			return errors.New("repeated Pi entry ID")
		}
		message, err := visibleMessage(e)
		if err != nil {
			return err
		}
		message.Content = clipText(message.Content, PreviewMaxBytes/2)
		const nodeOverhead = 128
		t.keys += len(e.ID) + len(e.ParentID) + nodeOverhead
		if t.keys > PreviewMaxBytes {
			return errors.New("session exceeds preview tree size limit")
		}
		t.nodes[e.ID] = previewEntry{e.ParentID, message}
		t.order = append(t.order, e.ID)
		t.bytes += len(message.Content)
		for t.bytes > PreviewMaxBytes/2 && t.head < len(t.order) {
			id := t.order[t.head]
			old := t.nodes[id]
			t.bytes -= len(old.body.Content)
			old.body = Message{}
			t.nodes[id] = old
			t.head++
		}
	}
	return nil
}

func (t *previewTree) cost() int { return t.bytes + t.keys }

func (t *previewTree) branch(limit int) []Message {
	if len(t.order) == 0 {
		return nil
	}
	limit = max(0, limit)
	if limit == 0 {
		limit = previewEntries
	}
	var result []Message
	for id, steps := t.order[len(t.order)-1], 0; id != "" && steps < len(t.order) && len(result) < limit; steps++ {
		node := t.nodes[id]
		if node.body.Content != "" {
			result = append(result, node.body)
		}
		id = node.parent
	}
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	return result
}
