package piagent

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/agent/pitranscript"
	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/hostframe"
)

func (a *Adapter) activeAttempt(convID int64) *attempt {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.active[convID]
}

func (a *Adapter) CurrentTurn(convID int64, thread string) string {
	r := a.activeAttempt(convID)
	if r == nil || !r.matchesThread(thread) {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current
}

func (a *Adapter) Steer(ctx context.Context, req engine.TurnRequest, expected string) error {
	r := a.activeAttempt(req.ConvID)
	if r == nil || !r.matchesThread(req.ThreadID) {
		return engine.ErrSteerExpired
	}
	if r.remote != nil {
		return r.steerRemote(ctx, req, expected)
	}
	q, err := delivery(req)
	if err != nil {
		return &engine.InputRejected{Reason: err.Error()}
	}
	w, t, err := dial(ctx, r.endpoint)
	if err != nil {
		return err
	}
	defer w.close()
	if t != r.target {
		return engine.ErrSteerExpired
	}
	q.Target, q.Mode, q.ExpectedRun = &t, "steer", expected
	var result struct{ Status string }
	var observed event
	if err := w.call(q, &result, func(ev event) {
		if ev.Type == "input" && ev.InputID == req.TurnKey {
			observed = ev
		}
	}); err != nil {
		return err
	}
	switch result.Status {
	case "steer_expired", "wrong_target":
		return engine.ErrSteerExpired
	case "already_admitted":
		return errors.New("Pi steering input is already admitted")
	case "queued":
		if observed.Type != "" {
			return steeredInputResult(observed, t, expected)
		}
		return awaitSteeredInput(w, t, req.TurnKey, expected)
	default:
		return fmt.Errorf("unexpected Pi steering status %q", result.Status)
	}
}

func awaitSteeredInput(w *wire, t target, key, expected string) error {
	for i := 0; i < maxWireEvents; i++ {
		ev, err := hostframe.Read[event](w.conn)
		if err != nil {
			return err
		}
		if ev.Type != "input" || ev.InputID != key {
			continue
		}
		return steeredInputResult(ev, t, expected)
	}
	return errors.New("Pi steering exceeded host event limit")
}

func steeredInputResult(ev event, t target, expected string) error {
	switch {
	case ev.Target == t && ev.Status == "delivered" && ev.RunID == expected:
		return nil
	case ev.Status == "steer_expired" || ev.Status == "wrong_target":
		return engine.ErrSteerExpired
	default:
		return fmt.Errorf("Pi did not confirm steering input in the target run: %s", ev.Status)
	}
}

func (a *Adapter) ObserveSteer(ctx context.Context, _ int64, thread, key, expected string) (string, bool, error) {
	id, err := ParseThreadID(thread)
	if err != nil || thread == "" {
		return "", false, err
	}
	id, err = a.resolveSession(id)
	if err != nil {
		return "", false, err
	}
	stopped := false
	if host, ok := a.cfg.Hosts.(interface {
		WriterStopped(session.SessionID) (bool, error)
	}); ok {
		stopped, err = host.WriterStopped(id)
		if err != nil {
			return "", false, err
		}
	}
	tree, err := readSteerTarget(ctx, id)
	if errors.Is(err, os.ErrNotExist) {
		return "", stopped, nil
	}
	if err != nil {
		if stopped && ctx.Err() == nil {
			return "", true, nil // the queue can move on as unconfirmed
		}
		return "", false, err
	}
	return steerEvidence(tree, key, expected, stopped)
}

func readSteerTarget(ctx context.Context, id session.SessionID) (*pitranscript.Tree, error) {
	tree, err := readTarget(ctx, id)
	if errors.Is(err, pitranscript.ErrTreeByteLimit) {
		return readRecentTarget(ctx, id)
	}
	return tree, err
}

func steerEvidence(tree *pitranscript.Tree, key, expected string, stopped bool) (string, bool, error) {
	_, run, found, err := tree.Lookup(key)
	if err == nil && !found {
		_, run, found, err = tree.Lookup(remoteSteerKey(key))
	}
	if err != nil || found {
		if run.RunID != "" && run.RunID != expected {
			return "", false, errors.New("Pi steering input belongs to another run")
		}
		// The host only delivers an input with this key to the pinned run.
		return expected, false, err
	}
	_, run, _, err = tree.Lookup(expected)
	return "", stopped || run.Outcome != "", err
}
