package piagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

const (
	remotePoll       = time.Second
	remoteHandoffMax = 20 * time.Second
	remoteNoHost     = "Pi host is not available on the target machine"
	cancelledQueued  = "cancelled_queued"
)

type Remote struct {
	Mailbox        *exchange.Store
	Route          func(session.SessionID) (host, path string, err error)
	Fence          func() error
	Admit          func() (release func(), ok bool)
	FilesDir       string
	ObserveFailure func()
	RequestID      func() string
}

type remoteTurn struct {
	config  *Remote
	request exchange.HostRequest
}

func (a *Adapter) remoteRoute(id session.SessionID) (host, path string, err error) {
	if a.cfg.Remote == nil || id.Path == "" {
		return "", "", nil
	}
	return a.cfg.Remote.Route(id)
}

// TranscriptProgressFor uses the shared JSONL for progress from remote hosts.
func (a *Adapter) TranscriptProgressFor(thread string) bool {
	if a.cfg.Remote == nil || thread == "" {
		return false
	}
	remote, err := a.threadIsRemote(thread)
	if err != nil && a.cfg.Remote.ObserveFailure != nil {
		a.cfg.Remote.ObserveFailure()
	}
	return err == nil && remote
}

func (a *Adapter) threadIsRemote(thread string) (bool, error) {
	id, err := ParseThreadID(thread)
	if err != nil {
		return false, err
	}
	id, err = a.resolveSession(id)
	if err != nil {
		return false, err
	}
	host, _, err := a.remoteRoute(id)
	return host != "", err
}

func (a *Adapter) runRemote(ctx context.Context, req engine.TurnRequest, hooks engine.TurnHooks, id session.SessionID, host, path string) (engine.TurnOutcome, error) {
	remote := a.cfg.Remote
	release, allowed := remote.Admit()
	if !allowed {
		return engine.TurnOutcome{Status: engine.StatusFailed, NotStarted: true, HostCapacity: true, Error: ErrHostCapacity.Error()}, nil
	}
	defer release()
	request, err := remote.request(req, host, path, id.HeaderID)
	if err != nil {
		return notStarted(ctx, err)
	}
	run := newAttempt(target{id.Path, id.HeaderID}, req.TurnKey, Endpoint{})
	run.thread = req.ThreadID
	run.remote = &remoteTurn{config: remote, request: request}
	defer run.stopWait()
	if err := a.register(req.ConvID, run); err != nil {
		return notStarted(ctx, err)
	}
	defer a.remove(req.ConvID, run)
	if hooks.Cancelled != nil && hooks.Cancelled() {
		return cancelledBeforeStart(), nil
	}
	if err := remote.Fence(); err != nil {
		return notStarted(ctx, err)
	}
	if !run.begin() {
		return cancelledBeforeStart(), nil
	}
	err = remote.Mailbox.EnsureHost(request)
	close(run.admission)
	if err != nil {
		return uncertain(ctx, "", err)
	}
	out, pass, err := run.remote.awaitAdmission(ctx, run.cancelWait.Done())
	if !pass {
		return out, err
	}
	if hooks.Ready != nil {
		hooks.Ready()
	}
	return a.awaitRemoteRun(ctx, run, hooks)
}

func (r *Remote) request(req engine.TurnRequest, host, path, header string) (exchange.HostRequest, error) {
	out := exchange.HostRequest{ID: req.TurnKey, Host: host, SessionPath: path, SessionID: header,
		Message: req.Text, Model: req.Model, Effort: req.Effort, Queue: req.Queue, FilesDir: r.FilesDir}
	if req.TurnKey == "" || len(req.Images) > len(out.Images) {
		return out, errors.New("invalid Pi input ID or image count")
	}
	for i, image := range req.Images {
		rel, err := filepath.Rel(r.FilesDir, image)
		if err != nil || !filepath.IsLocal(rel) || rel == "." {
			return out, errors.New("remote Pi attachment is outside the shared files directory")
		}
		out.Images[i] = filepath.ToSlash(rel)
	}
	return out, nil
}

func (r *remoteTurn) awaitAdmission(ctx context.Context, cancelled <-chan struct{}) (engine.TurnOutcome, bool, error) {
	tick := time.NewTicker(remotePoll)
	defer tick.Stop()
	timer := time.NewTimer(remoteHandoffMax)
	defer timer.Stop()
	for {
		reply, found, err := r.config.Mailbox.HostResult(r.request.ID)
		if err == nil && found {
			return r.admissionOutcome(ctx, reply)
		}
		if err != nil && r.config.ObserveFailure != nil {
			r.config.ObserveFailure()
		}
		select {
		case <-cancelled:
			return cancelledBeforeStart(), false, nil
		case <-ctx.Done():
			return engine.TurnOutcome{}, false, ctx.Err()
		case <-timer.C:
			out, err := r.expire(ctx)
			return out, false, err
		case <-tick.C:
		}
	}
}

func (r *remoteTurn) admissionOutcome(ctx context.Context, reply exchange.HostReceipt) (engine.TurnOutcome, bool, error) {
	switch {
	case reply.State == exchange.HandoffUnknown:
		out, err := uncertain(ctx, "", errors.New("remote Pi handoff has no receipt or input mapping"))
		return out, false, err
	case reply.Error == remoteNoHost:
		if err := r.config.Mailbox.Ack(r.request.ID); err != nil {
			out, err := uncertain(ctx, "", err)
			return out, false, err
		}
		out, err := hostStartFailure(ctx, engine.ErrActiveWriter)
		return out, false, err
	case reply.Error != "":
		out, err := notStarted(ctx, errors.New(reply.Error))
		return out, false, err
	default:
		return engine.TurnOutcome{}, true, nil
	}
}

func (r *remoteTurn) expire(ctx context.Context) (engine.TurnOutcome, error) {
	if err := r.config.Fence(); err != nil {
		return uncertain(ctx, "", err)
	}
	withdrawn, err := r.config.Mailbox.WithdrawHost(r.request.Host, r.request.ID)
	if err != nil {
		return uncertain(ctx, "", err)
	}
	if withdrawn {
		return hostStartFailure(ctx, engine.ErrActiveWriter)
	}
	return uncertain(ctx, "", errors.New("remote Pi did not acknowledge the handoff"))
}

func (a *Adapter) awaitRemoteRun(ctx context.Context, run *attempt, hooks engine.TurnHooks) (engine.TurnOutcome, error) {
	tick := time.NewTicker(remotePoll)
	defer tick.Stop()
	return a.followRemoteRun(ctx, run, hooks, tick.C)
}

func (a *Adapter) followRemoteRun(ctx context.Context, run *attempt, hooks engine.TurnHooks, ticks <-chan time.Time) (engine.TurnOutcome, error) {
	var previous os.FileInfo
	for ctx.Err() == nil {
		out, done, err := a.inspectRemoteRun(ctx, run, hooks, &previous)
		if done {
			return out, err
		}
		if err != nil && run.remote.config.ObserveFailure != nil {
			run.remote.config.ObserveFailure()
		}
		select {
		case <-ctx.Done():
		case <-ticks:
		}
	}
	return engine.TurnOutcome{}, ctx.Err()
}

func (a *Adapter) inspectRemoteRun(ctx context.Context, run *attempt, hooks engine.TurnHooks, previous *os.FileInfo) (engine.TurnOutcome, bool, error) {
	mail := run.remote.config.Mailbox
	reply, found, err := mail.HostResult(remoteCancelKey(run.key))
	if err != nil {
		return engine.TurnOutcome{}, false, err
	}
	if found && len(reply.Lines) == 1 && reply.Lines[0] == cancelledQueued {
		return cancelledBeforeStart(), true, nil
	}
	if out, done, err := a.inspectRemoteTranscript(ctx, run, hooks, previous); done || err != nil {
		return out, done, err
	}
	if !run.delivered() {
		receipt, found, err := mail.HostResult(run.key)
		if err != nil {
			return engine.TurnOutcome{}, false, err
		}
		if found {
			if out, done, err := remoteInputOutcome(ctx, receipt.Disposition); done {
				return out, done, err
			}
		}
	}
	host, _, err := run.remote.config.Route(run.target.session())
	if err == nil && host != run.remote.request.Host {
		out, err := uncertain(ctx, run.runID(), errors.New("remote Pi writer changed before the run settled"))
		return out, true, err
	}
	return engine.TurnOutcome{}, false, err
}

func (a *Adapter) inspectRemoteTranscript(ctx context.Context, run *attempt, hooks engine.TurnHooks, previous *os.FileInfo) (engine.TurnOutcome, bool, error) {
	id := run.target.session()
	st, err := os.Stat(id.Path)
	if err != nil {
		return engine.TurnOutcome{}, false, err
	}
	if old := *previous; old != nil && os.SameFile(old, st) && old.Size() == st.Size() && old.ModTime().Equal(st.ModTime()) {
		return engine.TurnOutcome{}, false, nil
	}
	out, done, err := a.observeRemoteRun(ctx, run, id, hooks)
	if err == nil {
		*previous = st
	}
	return out, done, err
}

func (a *Adapter) observeRemoteRun(ctx context.Context, run *attempt, id session.SessionID, hooks engine.TurnHooks) (engine.TurnOutcome, bool, error) {
	if hooks.Activity != nil {
		hooks.Activity()
	}
	out, found, err := a.Lookup(ctx, 0, ThreadID(id), run.key)
	if err != nil || !found {
		return out, false, err
	}
	native := out.CodexTurnID
	if native == "" && out.Status == engine.StatusInProgress {
		native = run.key
	}
	run.mu.Lock()
	run.native, run.current, run.mapped = native, native, true
	run.mu.Unlock()
	run.started(hooks, native)
	return out, out.Status != engine.StatusInProgress && out.Status != engine.StatusUnknown, nil
}

func remoteInputOutcome(ctx context.Context, status exchange.HostDisposition) (engine.TurnOutcome, bool, error) {
	switch status {
	case exchange.HostHandled:
		return engine.TurnOutcome{Status: engine.StatusCompleted}, true, nil
	case exchange.HostFailed, exchange.HostWrongTarget:
		out, err := notStarted(ctx, errors.New("Pi input did not produce a settled run"))
		return out, true, err
	default:
		return engine.TurnOutcome{}, false, nil
	}
}

func remoteCancelKey(id string) string { return "cancel:" + id }

func (r *attempt) cancelRemote() error {
	remote, req := r.remote.config, r.remote.request
	if err := remote.Fence(); err != nil {
		return err
	}
	withdrawn, err := remote.Mailbox.WithdrawHost(req.Host, req.ID)
	if err != nil {
		return err
	}
	if withdrawn {
		r.stopWait()
		return nil
	}
	return remote.Mailbox.EnsureHost(exchange.HostRequest{
		ID: remoteCancelKey(req.ID), Host: req.Host, SessionPath: req.SessionPath, SessionID: req.SessionID,
		Operation: exchange.HostCancel, TargetInput: req.ID,
	})
}
