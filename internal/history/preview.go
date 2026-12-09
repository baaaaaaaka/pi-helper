package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const previewReaderBytes = 512 << 10

type previewEntry struct {
	parent     string
	body       Message
	start, end int64
}

type previewTree struct {
	nodes map[string]previewEntry
	order []string
	bytes int
	head  int
	keys  int
}

type savedPreview struct {
	id     session.SessionID
	stat   os.FileInfo
	cp     session.Checkpoint
	reader *session.Reader
	tree   previewTree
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
	messages, err := state.tree.branch(ctx, id.Path, maxMessages)
	return FormatPreviewMessages(messages, maxLen), err
}

func scanPreview(ctx context.Context, id session.SessionID, st os.FileInfo, previous savedPreview) (savedPreview, error) {
	state := previous
	if state.tree.nodes == nil {
		state = savedPreview{id: id, tree: previewTree{nodes: make(map[string]previewEntry)}}
	}
	r := state.reader
	if r == nil {
		var err error
		r, err = session.Resume(id.Path, state.cp)
		if err != nil {
			return savedPreview{}, err
		}
	}
	state.reader = nil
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
		r.CompactPending()
		if r.Scanned() >= st.Size() {
			if r.Scanned() > cp.Offset {
				state.reader = r
			}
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
		node := previewEntry{parent: e.ParentID, body: message}
		if message.Content != "" {
			node.start, node.end = e.Start, e.End
		}
		t.nodes[e.ID] = node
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

func (t *previewTree) branch(ctx context.Context, path string, limit int) (_ []Message, err error) {
	if len(t.order) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = previewEntries
	}
	var recovered previewRecovery
	defer func() { err = errors.Join(err, recovered.close()) }()
	var result []Message
	remaining := PreviewMaxBytes / 2
	for id, steps := t.order[len(t.order)-1], 0; id != "" && steps < len(t.order) && len(result) < limit && remaining > 0; steps++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		node := t.nodes[id]
		body := node.body
		if body.Content == "" && node.end != 0 {
			body, err = recovered.read(path, id, node)
			if err != nil {
				return nil, err
			}
		}
		if body.Content != "" {
			body.Content = clipText(body.Content, remaining)
			remaining -= len(body.Content)
			result = append(result, body)
		}
		id = node.parent
	}
	slices.Reverse(result)
	return result, nil
}
