package piagent

import (
	"context"
	"errors"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

func (a *Adapter) Lookup(ctx context.Context, _ int64, threadID, turnKey string) (TurnOutcome, bool, error) {
	id, err := ParseThreadID(threadID)
	if err != nil || threadID == "" {
		return TurnOutcome{}, false, err
	}
	tree, err := readTarget(ctx, id)
	if errors.Is(err, os.ErrNotExist) {
		return TurnOutcome{}, false, nil
	}
	if err != nil {
		return TurnOutcome{}, false, err
	}
	_, run, found, err := tree.Lookup(turnKey)
	if err != nil || !found {
		return TurnOutcome{}, found, err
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

func outcome(run pitranscript.Run) TurnOutcome {
	out := TurnOutcome{Status: StatusUnknown, CodexTurnID: run.RunID, Unconfirmed: run.RunID == ""}
	switch run.Outcome {
	case "completed":
		out.Status, out.Final = StatusCompleted, run.Final.Text
	case "aborted":
		out.Status = StatusInterrupted
	case "error":
		out.Status = StatusFailed
	}
	out.Error = run.Final.Error
	out.Usage = Usage{Input: run.Final.Input + run.Final.Cached, Cached: run.Final.Cached,
		Output: run.Final.Output, Total: run.Final.Total}
	return out
}
