package piagent

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
	"github.com/baaaaaaaka/pi-helper/internal/hostframe"
)

var ErrHostCapacity = errors.New("all host slots are in use")

func (a *Adapter) Run(ctx context.Context, req engine.TurnRequest, hooks engine.TurnHooks) (engine.TurnOutcome, error) {
	id, err := ParseThreadID(req.ThreadID)
	if err != nil {
		return notStarted(ctx, err)
	}
	id, err = a.resolveSession(id)
	if err != nil {
		return notStarted(ctx, err)
	}
	host, path, err := a.remoteRoute(id)
	if err != nil {
		return notStarted(ctx, err)
	}
	if host != "" {
		return a.runRemote(ctx, req, hooks, id, host, path)
	}
	return a.runLocal(ctx, req, hooks, id)
}

func (a *Adapter) runLocal(ctx context.Context, req engine.TurnRequest, hooks engine.TurnHooks, id session.SessionID) (engine.TurnOutcome, error) {
	q, err := delivery(req)
	if err != nil {
		return notStarted(ctx, err)
	}
	lease, err := a.cfg.Hosts.Acquire(ctx, req.ConvID, id, req.Cwd)
	if err != nil {
		return hostStartFailure(ctx, err)
	}
	defer lease.Release()
	w, t, err := dial(ctx, lease.Endpoint())
	if err != nil {
		return notStarted(ctx, err)
	}
	defer w.close()
	if req.ThreadID != "" && t.session() != id {
		return notStarted(ctx, errors.New("Pi host is bound to another session"))
	}
	run := newAttempt(t, req.TurnKey, lease.Endpoint())
	run.thread = req.ThreadID
	defer run.stopWait()
	if err := a.register(req.ConvID, run); err != nil {
		return notStarted(ctx, err)
	}
	defer a.remove(req.ConvID, run)
	if req.ThreadID == "" && hooks.ThreadStarted != nil {
		if err := hooks.ThreadStarted(ThreadID(t.session())); err != nil {
			return notStarted(ctx, err)
		}
	}
	hooks = a.titleHooks(ctx, req, hooks, run.target)
	return a.submit(ctx, w, req, hooks, run, q)
}

func hostStartFailure(ctx context.Context, err error) (engine.TurnOutcome, error) {
	const hostWriterBusyExit, hostMissingNodeExit = 73, 74
	var exit *exec.ExitError
	code := 0
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	if ctx.Err() == nil && (code == hostWriterBusyExit || errors.Is(err, sessionlease.ErrBusy) || errors.Is(err, engine.ErrActiveWriter)) {
		return engine.TurnOutcome{Status: engine.StatusFailed, NotStarted: true, ActiveWriter: true, Error: engine.ErrActiveWriter.Error()}, nil
	}
	if ctx.Err() == nil && errors.Is(err, ErrHostCapacity) {
		return engine.TurnOutcome{Status: engine.StatusFailed, NotStarted: true, HostCapacity: true, Error: err.Error()}, nil
	}
	if code == hostMissingNodeExit {
		err = errors.New("/usr/bin/env: 'node': No such file or directory")
	}
	return notStarted(ctx, err)
}

func (a *Adapter) submit(ctx context.Context, w *wire, req engine.TurnRequest, hooks engine.TurnHooks, r *attempt, q request) (engine.TurnOutcome, error) {
	if err := configure(w, r, req); err != nil {
		return notStarted(ctx, err)
	}
	if (hooks.Cancelled != nil && hooks.Cancelled()) || !r.begin() {
		return cancelledBeforeStart(), nil
	}
	q.Target = &r.target
	var result struct{ Status string }
	err := w.call(q, &result, r.track)
	close(r.admission)
	switch {
	case err != nil:
		var rejected *replyError
		if errors.As(err, &rejected) {
			return notStarted(ctx, err)
		}
		return uncertain(ctx, r.runID(), err)
	case result.Status == "already_admitted":
		return uncertain(ctx, r.runID(), errors.New("Pi input is already admitted"))
	case result.Status == "wrong_target":
		return notStarted(ctx, errors.New("Pi host session changed before admission"))
	case result.Status != "queued":
		return uncertain(ctx, r.runID(), fmt.Errorf("unexpected Pi admission status %q", result.Status))
	}
	if hooks.Ready != nil {
		hooks.Ready()
	}
	stop := context.AfterFunc(r.cancelWait, w.close)
	defer stop()
	return a.awaitRun(ctx, w, r, hooks)
}

func configure(w *wire, r *attempt, req engine.TurnRequest) error {
	if req.Model != "" && req.Model != "default" {
		provider, model, ok := strings.Cut(req.Model, "/")
		if !ok || provider == "" || model == "" {
			return errors.New("Pi model must use provider/model")
		}
		q := request{Type: "set_model", Target: &r.target, Provider: provider, Model: model}
		if err := w.call(q, new(struct{}), r.track); err != nil {
			return err
		}
	}
	if req.Effort != "" {
		q := request{Type: "set_thinking", Target: &r.target, Level: req.Effort}
		return w.call(q, new(struct{}), r.track)
	}
	return nil
}

func cancelledBeforeStart() engine.TurnOutcome {
	return engine.TurnOutcome{Status: engine.StatusInterrupted, NotStarted: true, Error: "cancelled before Pi started the turn"}
}

func (a *Adapter) awaitRun(ctx context.Context, w *wire, r *attempt, hooks engine.TurnHooks) (engine.TurnOutcome, error) {
	for i := 0; i < maxWireEvents; i++ {
		ev, err := hostframe.Read[event](w.conn)
		if err != nil {
			if r.cancelWait.Err() != nil && ctx.Err() == nil {
				return cancelledBeforeStart(), nil
			}
			return uncertain(ctx, r.runID(), err)
		}
		if !r.matches(ev) {
			continue
		}
		r.track(ev)
		r.notify(hooks, ev)
		switch ev.Type {
		case "input":
			if ev.InputID != r.key {
				continue
			}
			if ev.Status == "delivered" && hooks.InputDelivered != nil {
				hooks.InputDelivered()
				hooks.InputDelivered = nil
			}
			if out, done, err := inputOutcome(ctx, r, ev.Status); done {
				return out, err
			}
		case "run_end":
			if native := r.runID(); ev.RunID == native || (native == "" && r.delivered()) {
				return a.settled(ctx, r, ev, hooks)
			}
		}
	}
	return uncertain(ctx, r.runID(), errors.New("Pi run exceeded host event limit"))
}

func inputOutcome(ctx context.Context, r *attempt, status string) (engine.TurnOutcome, bool, error) {
	var out engine.TurnOutcome
	var err error
	switch status {
	case "handled":
		out.Status = engine.StatusCompleted
	case "wrong_target":
		out, err = notStarted(ctx, errors.New("Pi host session changed before submission"))
	case "failed":
		out, err = uncertain(ctx, r.runID(), errors.New("Pi input did not produce a settled run"))
	default:
		return out, false, nil
	}
	return out, true, err
}

func (a *Adapter) settled(ctx context.Context, r *attempt, ev event, hooks engine.TurnHooks) (engine.TurnOutcome, error) {
	out, found, err := a.Lookup(ctx, 0, ThreadID(r.target.session()), r.key)
	if err == nil && found && out.CodexTurnID == ev.RunID && out.Status != engine.StatusUnknown && out.Status != engine.StatusInProgress {
		r.started(hooks, out.CodexTurnID)
		return out, nil
	}
	if err == nil {
		err = errors.New("Pi run ended without a matching durable boundary")
	}
	return uncertain(ctx, ev.RunID, err)
}
