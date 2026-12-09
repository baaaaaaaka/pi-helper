package piagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

func (a *Adapter) Lookup(ctx context.Context, _ int64, threadID, turnKey string) (engine.TurnOutcome, bool, error) {
	id, err := ParseThreadID(threadID)
	if err != nil || threadID == "" {
		return engine.TurnOutcome{}, false, err
	}
	id, err = a.resolveSession(id)
	if errors.Is(err, os.ErrNotExist) {
		return engine.TurnOutcome{}, false, nil
	}
	if err != nil {
		return engine.TurnOutcome{}, false, err
	}
	tree, err := readTarget(ctx, id)
	recent := errors.Is(err, pitranscript.ErrTreeByteLimit)
	if recent {
		tree, err = readRecentTarget(ctx, id)
	}
	if errors.Is(err, os.ErrNotExist) {
		return engine.TurnOutcome{}, false, nil
	}
	if err != nil {
		return engine.TurnOutcome{}, false, err
	}
	_, run, found, err := tree.Lookup(turnKey)
	if err != nil || !found {
		if err == nil && recent {
			// The prefix may contain it. An absent suffix key cannot authorize replay.
			err = pitranscript.ErrTreeByteLimit
		}
		return engine.TurnOutcome{}, found, err
	}
	out := outcome(run)
	out.JoinedNativeRun = run.RunID != "" && run.RunID != turnKey
	return out, true, nil
}

func readRecentTarget(ctx context.Context, id session.SessionID) (*pitranscript.Tree, error) {
	tree, err := pitranscript.ReadRecentTree(ctx, id.Path)
	return checkTranscriptTarget(tree, err, id)
}

func readTarget(ctx context.Context, id session.SessionID) (*pitranscript.Tree, error) {
	tree, err := pitranscript.ReadTree(ctx, id.Path)
	return checkTranscriptTarget(tree, err, id)
}

func checkTranscriptTarget(tree *pitranscript.Tree, err error, id session.SessionID) (*pitranscript.Tree, error) {
	if err != nil {
		return nil, err
	}
	if tree.Session == id {
		return tree, nil
	}
	if tree.Session.HeaderID == id.HeaderID {
		resolved, err := filepath.EvalSymlinks(id.Path)
		if err != nil {
			return nil, err
		}
		if resolved == tree.Session.Path {
			return tree, nil
		}
	}
	return nil, errors.New("Pi session identity changed")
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
		out.Capacity = capacityError(run.Final.Error)
		out.Progressed = strings.TrimSpace(run.Final.Text) != ""
	case "":
		// The input was delivered, but no durable end proves how the run stopped.
		out.Status = engine.StatusInProgress
	}
	out.Error = providerError(run.Final.Error)
	out.Model = run.Final.Model
	out.Usage = engine.Usage{Input: run.Final.Input + run.Final.Cached, Cached: run.Final.Cached,
		Output: run.Final.Output, Total: run.Final.Total}
	return out
}

func providerError(message string) string {
	status, body, ok := strings.Cut(strings.TrimSpace(message), " ")
	status = strings.TrimSuffix(status, ":")
	if _, err := strconv.Atoi(status); !ok || len(status) != 3 || err != nil || len(body) > 16<<10 {
		return message
	}
	var wrapper struct {
		Message string
		Error   struct{ Message string }
	}
	if json.Unmarshal([]byte(body), &wrapper) != nil {
		return message
	}
	if strings.TrimSpace(wrapper.Error.Message) != "" {
		return wrapper.Error.Message
	}
	if strings.TrimSpace(wrapper.Message) != "" {
		return wrapper.Message
	}
	return message
}

// Pi records provider errors as text. The two capacity diagnostics are inherited
// from cxp, and a leading 529 is the HTTP status emitted by the Pi providers.
func capacityError(message string) bool {
	message = strings.ToLower(strings.TrimSpace(message))
	return message == "529" || strings.HasPrefix(message, "529 ") || strings.HasPrefix(message, "529:") ||
		strings.Contains(message, "selected model is at capacity") ||
		strings.Contains(message, "server overloaded")
}

// AttemptKey keeps recovery probes from mistaking an earlier failed Pi run
// for the outcome of a continuation that may have crossed the socket.
func (*Adapter) AttemptKey(key string, attempt int) string {
	if attempt <= 1 {
		return key
	}
	return key + ":attempt:" + strconv.Itoa(attempt)
}
