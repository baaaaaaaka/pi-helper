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
	r, err := session.Open(id.Path)
	if err != nil {
		return "", err
	}
	tree := previewTree{nodes: make(map[string]previewEntry)}
	for i := 0; i < previewBatches && len(tree.order) < previewEntries; i++ {
		entries, cp, err := r.Next(ctx, previewChunk)
		if err != nil {
			return "", err
		}
		if id.HeaderID != "" && r.SessionID() != id {
			return "", fmt.Errorf("session identity changed: %s", id.Path)
		}
		if err := tree.add(entries); err != nil {
			return "", err
		}
		if cp.Offset >= st.Size() || (len(entries) == 0 && st.Size()-cp.Offset <= previewChunk) {
			break
		}
	}
	return FormatPreviewMessages(tree.branch(maxMessages), maxLen), nil
}

func (t *previewTree) add(entries []session.Entry) error {
	for _, e := range entries {
		if len(t.order) == previewEntries {
			return nil
		}
		if _, exists := t.nodes[e.ID]; exists {
			return errors.New("repeated Pi entry ID")
		}
		message, err := visibleMessage(e)
		if err != nil {
			return err
		}
		message.Content = clipText(message.Content, PreviewMaxBytes/2)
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
