package pitranscript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

const (
	snapshotBudget = 4 << 20
	maxTreeEntries = 200_000
	maxTreeBytes   = 512 << 20
	maxTreeBatches = maxTreeEntries + maxTreeBytes/snapshotBudget + 1
)

var ErrTreeByteLimit = errors.New("Pi session exceeds snapshot byte limit")

type Tree struct {
	Session session.SessionID
	entries []session.Entry
	index   map[string]int
	inputs  map[string]int
	mapped  map[int]Input
	runs    map[int]Boundary
}

type Run struct {
	Boundary
	Final Assistant
}

// ReadTree reads a single complete prefix. An append that starts after the
// initial stat cannot change that prefix or become the snapshot's leaf.
func ReadTree(ctx context.Context, path string) (*Tree, error) {
	reader, err := session.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(reader.SessionID().Path)
	if err != nil {
		return nil, err
	}
	if st.Size() > maxTreeBytes {
		return nil, ErrTreeByteLimit
	}
	tree := newTree()
	if err := tree.read(ctx, reader, st.Size()); err != nil {
		return nil, err
	}
	if err := verifySnapshot(reader.SessionID().Path, st); err != nil {
		return nil, err
	}
	tree.Session = reader.SessionID()
	if tree.Session.HeaderID == "" {
		return nil, errors.New("Pi session has no complete header")
	}
	return tree, nil
}

func newTree() *Tree {
	return &Tree{index: make(map[string]int), inputs: make(map[string]int),
		mapped: make(map[int]Input), runs: make(map[int]Boundary)}
}

func verifySnapshot(path string, before os.FileInfo) error {
	after, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || after.Size() < before.Size() ||
		(after.Size() == before.Size() && !after.ModTime().Equal(before.ModTime())) {
		return errors.New("Pi session changed during snapshot")
	}
	return nil
}

func (t *Tree) read(ctx context.Context, reader *session.Reader, size int64) error {
	var offset, stalled int64
	for batch := 0; batch < maxTreeBatches && offset+stalled < size; batch++ {
		entries, cp, err := reader.Next(ctx, min(snapshotBudget, size-offset))
		if err != nil {
			return err
		}
		if err := t.add(entries, size); err != nil {
			return err
		}
		if cp.Offset < offset {
			return errors.New("Pi session was rewritten during snapshot")
		}
		if cp.Offset == offset {
			stalled += snapshotBudget
		} else {
			offset, stalled = cp.Offset, 0
		}
	}
	if offset+stalled < size {
		return errors.New("Pi session exceeds snapshot scan limit")
	}
	return nil
}

func (t *Tree) add(entries []session.Entry, size int64) error {
	for _, e := range entries {
		if e.End > size {
			break
		}
		if _, exists := t.index[e.ID]; exists || len(t.entries) == maxTreeEntries {
			return fmt.Errorf("duplicate Pi entry or snapshot entry limit reached: %s", e.ID)
		}
		i := len(t.entries)
		t.index[e.ID] = i
		t.entries = append(t.entries, e)
		if e.Type == "custom" {
			if err := t.indexCustom(i, e); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *Tree) indexCustom(i int, entry session.Entry) error {
	outputs, err := Decode(entry)
	if err != nil || len(outputs) == 0 {
		return err
	}
	if input := outputs[0].Input; input != nil && input.InputID != "" {
		t.inputs[input.InputID] = i
		t.mapped[i] = *input
	}
	if run := outputs[0].Run; run != nil && run.RunID != "" {
		t.runs[i] = *run
	}
	return nil
}

func (t *Tree) leaf() string {
	if len(t.entries) == 0 {
		return ""
	}
	return t.entries[len(t.entries)-1].ID
}

func (t *Tree) Branch(leaf string) ([]session.Entry, error) {
	var entries []session.Entry
	for leaf != "" {
		i, ok := t.index[leaf]
		if !ok || len(entries) == len(t.entries) {
			return nil, fmt.Errorf("invalid Pi ancestor: %s", leaf)
		}
		entry := t.entries[i]
		entries = append(entries, entry)
		leaf = entry.ParentID
	}
	slices.Reverse(entries)
	return entries, nil
}

func (t *Tree) assistant(id string) (Assistant, bool, error) {
	i, ok := t.index[id]
	if !ok || t.entries[i].Type != "message" || t.entries[i].Oversize {
		return Assistant{}, false, nil
	}
	var data struct{ Message message }
	if err := json.Unmarshal(t.entries[i].Raw, &data); err != nil {
		return Assistant{}, false, err
	}
	if data.Message.Role != "assistant" {
		return Assistant{}, false, nil
	}
	a, err := data.Message.assistant()
	return a, true, err
}
