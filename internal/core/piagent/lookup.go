package piagent

import (
	"context"
	"errors"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

func (a *Adapter) Lookup(ctx context.Context, _ int64, threadID, turnKey string) (engine.TurnOutcome, bool, error) {
	id, err := ParseThreadID(threadID)
	if err != nil || threadID == "" {
		return engine.TurnOutcome{}, false, err
	}
	tree, err := readTarget(ctx, id)
	if errors.Is(err, os.ErrNotExist) {
		return engine.TurnOutcome{}, false, nil
	}
	if err != nil {
		return engine.TurnOutcome{}, false, err
	}
	_, run, found, err := tree.Lookup(turnKey)
	if err != nil || !found {
		return engine.TurnOutcome{}, found, err
	}
	out := outcome(run)
	return out, true, nil
}

func readTarget(ctx context.Context, id session.SessionID) (*pitranscript.Tree, error) {
	tree, err := pitranscript.ReadTree(ctx, id.Path)
	if err != nil {
		return nil, err
	}
	if tree.Session != id {
		return nil, errors.New("Pi session identity changed")
	}
	return tree, nil
}

func outcome(run pitranscript.Run) engine.TurnOutcome {
	out := engine.TurnOutcome{Status: engine.StatusUnknown, CodexTurnID: run.RunID, Unconfirmed: run.RunID == ""}
	switch run.Outcome {
	case "completed":
		out.Status, out.Final = engine.StatusCompleted, run.Final.Text
	case "aborted":
		out.Status = engine.StatusInterrupted
	case "error":
		out.Status = engine.StatusFailed
	case "":
		// The input was delivered, but no durable end proves how the run stopped.
		out.Status = engine.StatusInProgress
	}
	out.Error = run.Final.Error
	out.Model = run.Final.Model
	out.Usage = engine.Usage{Input: run.Final.Input + run.Final.Cached, Cached: run.Final.Cached,
		Output: run.Final.Output, Total: run.Final.Total}
	return out
}
