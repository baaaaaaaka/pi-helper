package piagent

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

// DeliverRemote only uses a live local host. The mailbox has already committed
// the handoff marker, so failures after sending admission are ambiguous.
func DeliverRemote(ctx context.Context, hosts HostControl, id session.SessionID, req exchange.HostRequest) (exchange.CLIResult, error) {
	ref, found, err := hosts.Find(ctx, id)
	if err != nil {
		return exchange.CLIResult{}, err
	}
	if !found {
		return exchange.CLIResult{Error: remoteNoHost}, nil
	}
	defer ref.Release()
	w, t, err := dial(ctx, ref.Endpoint())
	if err != nil {
		return exchange.CLIResult{}, err
	}
	defer w.close()
	if t.session() != id {
		return exchange.CLIResult{Error: remoteNoHost}, nil
	}
	switch req.Operation {
	case exchange.HostInput:
		return admitRemote(w, t, req)
	case exchange.HostCancel:
		return cancelRemote(ctx, w, t, ref.Endpoint(), req.TargetInput)
	default:
		return exchange.CLIResult{Error: "unknown remote Pi operation"}, nil
	}
}

func admitRemote(w *wire, t target, req exchange.HostRequest) (exchange.CLIResult, error) {
	turn := engine.TurnRequest{TurnKey: req.ID, Text: req.Message, Model: req.Model, Effort: req.Effort, Queue: req.Queue}
	for _, path := range req.Images {
		if path != "" {
			turn.Images = append(turn.Images, path)
		}
	}
	q, err := delivery(turn)
	if err != nil {
		return exchange.CLIResult{Error: err.Error()}, nil
	}
	if err := configure(w, &attempt{target: t}, turn); err != nil {
		return exchange.CLIResult{Error: err.Error()}, nil
	}
	q.Target = &t
	var reply struct{ Status string }
	if err := w.call(q, &reply, nil); err != nil {
		var rejected *replyError
		if errors.As(err, &rejected) {
			return exchange.CLIResult{Error: err.Error()}, nil
		}
		return exchange.CLIResult{}, err
	}
	switch reply.Status {
	case "queued":
		return exchange.CLIResult{}, nil
	case "wrong_target":
		return exchange.CLIResult{Error: remoteNoHost}, nil
	default:
		return exchange.CLIResult{}, fmt.Errorf("remote Pi admission reported %q", reply.Status)
	}
}

func cancelRemote(ctx context.Context, w *wire, t target, ep Endpoint, key string) (exchange.CLIResult, error) {
	if key == "" {
		return exchange.CLIResult{Error: "remote Pi cancellation requires an input ID"}, nil
	}
	run := newAttempt(t, key, ep)
	defer run.stopWait()
	selected, err := run.cancelExact(w, key)
	if err != nil {
		return exchange.CLIResult{}, err
	}
	if run.cancelWait.Err() != nil {
		return exchange.CLIResult{Lines: []string{cancelledQueued}}, nil
	}
	if !selected {
		err = run.cancelInjected(ctx, w)
	}
	return exchange.CLIResult{}, err
}

func RecoverRemote(ctx context.Context, id session.SessionID, req exchange.HostRequest) (exchange.CLIResult, bool, error) {
	if req.Operation != exchange.HostInput {
		return exchange.CLIResult{}, false, nil
	}
	tree, err := pitranscript.ReadTree(ctx, id.Path)
	if errors.Is(err, pitranscript.ErrTreeByteLimit) {
		tree, err = pitranscript.ReadRecentTree(ctx, id.Path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return exchange.CLIResult{}, false, nil
	}
	if err != nil {
		return exchange.CLIResult{}, false, err
	}
	if tree.Session != id {
		return exchange.CLIResult{}, false, nil
	}
	_, _, ok, err := tree.Lookup(req.ID)
	return exchange.CLIResult{}, ok, err
}
