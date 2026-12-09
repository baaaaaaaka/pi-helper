package pitranscript

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const (
	recentTreeBytes = 16 << 20
	recentHeadBytes = 64 << 10
)

// ReadRecentTree reads a bounded suffix for positive run evidence. A
// missing entry in this tree does not establish absence in the session.
func ReadRecentTree(ctx context.Context, path string) (_ *Tree, err error) {
	reader, err := session.Open(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(reader.SessionID().Path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	before, err := f.Stat()
	if err != nil {
		return nil, err
	}
	_, _, err = reader.Next(ctx, recentHeadBytes)
	if err != nil {
		return nil, err
	}
	id := reader.SessionID()
	if id.HeaderID == "" {
		return nil, errors.New("Pi session has no complete header")
	}
	n := min(recentTreeBytes, before.Size())
	data := make([]byte, n)
	if _, err := f.ReadAt(data, before.Size()-n); err != nil {
		return nil, err
	}
	// Discard the first line, which either crosses the window's edge or is the header.
	_, data, _ = bytes.Cut(data, []byte{'\n'})
	tree := newTree()
	tree.Session = id
	if err := tree.readRecent(ctx, data); err != nil {
		return nil, err
	}
	if err := verifySnapshot(id.Path, before); err != nil {
		return nil, err
	}
	return tree, nil
}

func (t *Tree) readRecent(ctx context.Context, data []byte) error {
	for range maxTreeEntries {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, next, complete := bytes.Cut(data, []byte{'\n'})
		if !complete {
			return nil
		}
		data = next
		entry := session.Entry{Raw: line}
		if err := json.Unmarshal(line, &entry); err != nil {
			return err
		}
		if entry.Type == "" || entry.ID == "" {
			return errors.New("invalid Pi entry in recent transcript")
		}
		if err := t.add([]session.Entry{entry}, 0); err != nil {
			return err
		}
	}
	return errors.New("Pi recent transcript exceeds entry limit")
}
