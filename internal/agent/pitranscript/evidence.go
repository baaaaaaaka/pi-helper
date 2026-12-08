package pitranscript

import (
	"errors"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

// Lookup requires a durable input mapping. A marker from a later run or
// a sibling branch cannot settle that input.
func (t *Tree) Lookup(key string) (Input, Run, bool, error) {
	mapping, ok := t.inputs[key]
	if !ok {
		return Input{}, Run{}, false, nil
	}
	input := t.mapped[mapping]
	user, ok := t.index[input.EntryID]
	if !ok || t.entries[user].Type != "message" || t.entries[mapping].ParentID != input.EntryID {
		return Input{}, Run{}, false, errors.New("invalid Pi input mapping")
	}
	for i := mapping + 1; i < len(t.entries); i++ {
		b, ok := t.runs[i]
		if !ok || !t.containsInput(i, mapping, b) {
			continue
		}
		a, ok, err := t.assistant(b.EntryID)
		if err != nil || (!ok && !t.entries[t.index[b.EntryID]].Oversize) {
			return input, Run{}, true, err
		}
		return input, Run{Boundary: b, Final: a}, true, nil
	}
	return input, Run{}, true, nil
}

func (t *Tree) containsInput(marker, input int, b Boundary) bool {
	root, ok := t.inputs[b.RunID]
	if !ok || root > input || b.EntryID == "" {
		return false
	}
	seenInput, seenFinal := false, false
	for i := marker; i > root; {
		parent, ok := t.index[t.entries[i].ParentID]
		if !ok || parent >= i {
			return false
		}
		if _, ended := t.runs[parent]; ended {
			return false
		}
		seenInput = seenInput || parent == input
		seenFinal = seenFinal || t.entries[parent].ID == b.EntryID
		i = parent
		if i == root {
			return seenInput && seenFinal
		}
	}
	return false
}

// ForkPoint uses the same native fallback as pih-host. When a turn is pinned,
// the turn and its final must both belong to the selected branch.
func (t *Tree) ForkPoint(runID string) (string, error) {
	branch, err := t.Branch(t.leaf())
	if err != nil {
		return "", err
	}
	var native string
	for i := len(branch) - 1; i >= 0; i-- {
		entry := branch[i]
		if b, ok := t.runs[t.index[entry.ID]]; ok {
			if b.completed(runID) && onBranch(branch[:i], b.EntryID) {
				return b.EntryID, nil
			}
			native = ""
		} else if entry.Type == "custom" {
			if _, mapped := t.mapped[t.index[entry.ID]]; mapped {
				native = ""
			}
		} else if runID == "" && native == "" && entry.Type == "message" {
			native, err = t.nativeFinal(entry.ID)
			if err != nil {
				return "", err
			}
		}
	}
	return native, nil
}

func (b Boundary) completed(runID string) bool {
	return b.Outcome == "completed" && (runID == "" || runID == b.RunID)
}

func (t *Tree) nativeFinal(id string) (string, error) {
	a, ok, err := t.assistant(id)
	if err == nil && ok && a.Stop == "stop" && len(a.Calls) == 0 {
		return id, nil
	}
	return "", err
}

func onBranch(branch []session.Entry, id string) bool {
	for _, e := range branch {
		if e.ID == id {
			return true
		}
	}
	return false
}

const maxCancelCandidates = 128

// CancelCandidates returns earlier delivered keys in the unclosed branch.
// The host must still compare each key with its exact currently running ID.
func (t *Tree) CancelCandidates(key string) ([]string, bool, error) {
	_, run, found, err := t.Lookup(key)
	if err != nil || !found || run.RunID != "" {
		return nil, false, err
	}
	var keys []string
	for i := t.inputs[key]; i >= 0 && len(keys) < maxCancelCandidates; {
		if _, ended := t.runs[i]; ended {
			break
		}
		if input, ok := t.mapped[i]; ok && input.InputID != key {
			keys = append(keys, input.InputID)
		}
		parent, ok := t.index[t.entries[i].ParentID]
		if !ok || parent >= i {
			break
		}
		i = parent
	}
	return keys, true, nil
}
