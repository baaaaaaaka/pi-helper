package piagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

type attempt struct {
	mu         sync.Mutex
	target     target
	thread     string
	remote     *remoteTurn
	key        string
	endpoint   Endpoint
	admission  chan struct{}
	cancelWait context.Context
	stopWait   context.CancelFunc
	submitted  bool
	cancelled  bool
	current    string
	native     string
	mapped     bool
	notified   bool
}

func newAttempt(t target, key string, endpoint Endpoint) *attempt {
	wait, stop := context.WithCancel(context.Background())
	return &attempt{target: t, key: key, endpoint: endpoint, admission: make(chan struct{}), cancelWait: wait, stopWait: stop}
}

func (r *attempt) matchesThread(thread string) bool {
	return thread == r.thread || thread == ThreadID(r.target.session())
}

func (r *attempt) begin() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancelled {
		return false
	}
	r.submitted = true
	return true
}

func (r *attempt) matches(ev event) bool {
	return ev.Target == r.target ||
		(ev.Target == (target{}) && ev.Type == "input" && ev.Source == "teams" && ev.InputID == r.key)
}

func (r *attempt) track(ev event) {
	if !r.matches(ev) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case ev.Type == "run_start":
		r.current = ev.RunID
		if ev.RunID == r.key {
			r.native = ev.RunID
		}
	case ev.Type == "run_end" && r.current == ev.RunID:
		r.current = ""
	case ev.Type == "input" && ev.InputID == r.key && ev.Status == "delivered":
		r.mapped = true
		if ev.RunID != "" {
			r.native = ev.RunID
		} else if r.current != "" {
			r.native = r.current
		}
	}
}

func (r *attempt) runID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.native
}

func (r *attempt) delivered() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mapped
}

func (r *attempt) notify(hooks engine.TurnHooks, ev event) {
	if hooks.Activity != nil {
		hooks.Activity()
	}
	native := r.runID()
	r.started(hooks, native)
	if hooks.Progress != nil && ev.Type == "run_progress" && ev.RunID == native && native != "" {
		hooks.Progress(ev.Text)
	}
	if hooks.Retrying != nil && ev.Event.Type == "auto_retry_start" && native != "" {
		message := providerError(ev.Event.Error)
		if ev.Event.Attempt > 0 && ev.Event.MaxAttempts >= ev.Event.Attempt {
			message = fmt.Sprintf("Reconnecting... %d/%d: %s", ev.Event.Attempt, ev.Event.MaxAttempts, message)
		}
		hooks.Retrying(message, "")
	}
}

func (r *attempt) started(hooks engine.TurnHooks, native string) {
	if native != "" && !r.notified {
		r.notified = true
		if hooks.Started != nil {
			hooks.Started(native)
		}
	}
}

func (a *Adapter) Interrupt(ctx context.Context, convID int64) error {
	return interruptAttempt(ctx, a.activeAttempt(convID))
}

func (a *Adapter) InterruptExecution(ctx context.Context, convID int64, key string) error {
	r := a.activeAttempt(convID)
	if r == nil || r.key != key {
		return nil
	}
	return interruptAttempt(ctx, r)
}

func interruptAttempt(ctx context.Context, r *attempt) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	r.cancelled = true
	submitted := r.submitted
	r.mu.Unlock()
	if !submitted {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.admission:
		if r.remote != nil {
			return r.cancelRemote()
		}
		return r.interrupt(ctx)
	}
}

func (r *attempt) interrupt(ctx context.Context) error {
	w, t, err := dial(ctx, r.endpoint)
	if err != nil {
		return err
	}
	defer w.close()
	if t != r.target {
		return errors.New("Pi host session changed before cancel")
	}
	native := r.runID()
	if native != "" {
		_, err = r.cancelExact(w, native)
		return err
	}
	cancelled, err := r.cancelExact(w, r.key)
	if err != nil || cancelled {
		return err
	}
	return r.cancelInjected(ctx, w)
}

func (r *attempt) cancelInjected(ctx context.Context, w *wire) error {
	tree, err := readTarget(ctx, r.target.session())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	keys, unresolved, err := tree.CancelCandidates(r.key)
	if err != nil || !unresolved {
		return err
	}
	for _, key := range keys {
		selected, err := r.cancelExact(w, key)
		if selected || err != nil {
			return err
		}
	}
	return errors.New("Pi host did not confirm a running ID for the injected input")
}

func (r *attempt) cancelExact(w *wire, key string) (bool, error) {
	var result struct {
		Queued  []string
		Running string
	}
	q := request{Type: "cancel", Target: &r.target, Selector: "`" + key + "`"}
	if err := w.call(q, &result, nil); err != nil {
		return false, err
	}
	for _, removed := range result.Queued {
		if removed == r.key {
			r.stopWait()
			return true, nil
		}
	}
	return result.Running == key, nil
}
