package piagent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

// ForkSnapshot is the single ancestor chain used by the child and its mirror.
type ForkSnapshot struct {
	Parent  session.SessionID
	Cwd     string
	Entries []session.Entry
}

func (a *Adapter) Fork(ctx context.Context, _ int64, threadID, lastTurnID, cwd string) (engine.Forked, error) {
	return a.ForkForCommand(ctx, threadID, lastTurnID, cwd, "")
}

func (a *Adapter) ForkForCommand(ctx context.Context, threadID, lastTurnID, cwd, command string) (engine.Forked, error) {
	parent, err := ParseThreadID(threadID)
	if err != nil {
		return engine.Forked{}, err
	}
	if parent.Path == "" {
		return engine.Forked{}, errors.New("Pi fork requires a parent session")
	}
	parent, err = a.resolveSession(parent)
	if err != nil {
		return engine.Forked{}, err
	}
	snapshot, err := a.forkSnapshot(ctx, parent, lastTurnID, cwd)
	if err != nil {
		return engine.Forked{}, err
	}
	child, err := a.publishFork(ctx, snapshot, command)
	if err != nil {
		return engine.Forked{}, err
	}
	if child.Path == "" || child.HeaderID == "" || child.Path == parent.Path || child.HeaderID == parent.HeaderID {
		return engine.Forked{}, errors.New("Pi fork did not create an independent session")
	}
	return engine.Forked{ThreadID: ThreadID(child), Path: child.Path}, nil
}

func (a *Adapter) publishFork(ctx context.Context, snapshot ForkSnapshot, command string) (session.SessionID, error) {
	if hosts, ok := a.cfg.Hosts.(interface {
		ForkForCommand(context.Context, ForkSnapshot, string) (session.SessionID, error)
	}); ok && command != "" {
		return hosts.ForkForCommand(ctx, snapshot, command)
	}
	return a.cfg.Hosts.Fork(ctx, snapshot)
}

func (a *Adapter) forkSnapshot(ctx context.Context, parent session.SessionID, runID, cwd string) (ForkSnapshot, error) {
	hostLeaf, live, err := a.liveForkPoint(ctx, parent, runID)
	if err != nil {
		return ForkSnapshot{}, err
	}
	tree, err := readTarget(ctx, parent)
	if err != nil {
		return ForkSnapshot{}, err
	}
	leaf := hostLeaf
	if !live {
		leaf, err = tree.ForkPoint(runID)
	}
	if err != nil {
		return ForkSnapshot{}, err
	}
	if leaf == "" && runID != "" {
		return ForkSnapshot{}, errors.New("requested Pi run is outside the completed fork history")
	}
	entries, err := tree.Branch(leaf)
	return ForkSnapshot{Parent: parent, Cwd: cwd, Entries: entries}, err
}

func (a *Adapter) liveForkPoint(ctx context.Context, parent session.SessionID, runID string) (string, bool, error) {
	lease, ok, err := a.cfg.Hosts.Find(ctx, parent)
	if err != nil || !ok {
		return "", ok, err
	}
	defer lease.Release()
	w, t, err := dial(ctx, lease.Endpoint())
	if err != nil {
		return "", true, err
	}
	defer w.close()
	if t.session() != parent {
		return "", true, errors.New("Pi host changed the fork parent")
	}
	var result struct {
		EntryID string
		Target  target
	}
	err = w.call(request{Type: "fork_point", Target: &t, RunID: runID}, &result, nil)
	if err == nil && result.Target != t {
		err = errors.New("Pi host changed the fork parent")
	}
	return result.EntryID, true, err
}

// Write publishes a new JSONL session atomically. The controller reserves the
// child path and holds its write lease across publication and startup.
func (s ForkSnapshot) Write(path, id string, now time.Time) (err error) {
	if !filepath.IsAbs(path) || path == s.Parent.Path || id == "" || id == s.Parent.HeaderID {
		return errors.New("invalid Pi fork destination")
	}
	for _, entry := range s.Entries {
		if entry.Oversize || len(entry.Raw) == 0 {
			return fmt.Errorf("Pi fork payload unavailable for entry %s", entry.ID)
		}
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".pih-fork-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(f.Name())) }()
	writeErr := s.writeTo(f, id, now)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

func (s ForkSnapshot) writeTo(f *os.File, id string, now time.Time) error {
	w := bufio.NewWriter(f)
	header := struct {
		Type          string    `json:"type"`
		Version       int       `json:"version"`
		ID            string    `json:"id"`
		Timestamp     time.Time `json:"timestamp"`
		Cwd           string    `json:"cwd"`
		ParentSession string    `json:"parentSession"`
	}{"session", 3, id, now.UTC(), s.Cwd, s.Parent.Path}
	if err := json.NewEncoder(w).Encode(header); err != nil {
		return err
	}
	for _, entry := range s.Entries {
		if _, err := w.Write(entry.Raw); err != nil {
			return err
		}
		if err := w.WriteByte('\n'); err != nil {
			return err
		}
	}
	return w.Flush()
}
