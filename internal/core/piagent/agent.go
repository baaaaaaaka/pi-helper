// Package piagent adapts the Pi host socket and session transcript to the engine.
package piagent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

const maxActive = 128

type Endpoint struct{ Socket, Token string }

type HostLease interface {
	Endpoint() Endpoint
	Release()
}

// HostControl holds the lifetime lease across submission and reconciliation.
// An empty target asks Acquire to create a session. Find never starts a host.
type HostControl interface {
	Prepare(context.Context) error
	Acquire(context.Context, int64, session.SessionID, string) (HostLease, error)
	Find(context.Context, session.SessionID) (HostLease, bool, error)
	Fork(context.Context, ForkSnapshot) (session.SessionID, error)
	Kill(int64)
	Maintain()
	Close()
}

type Config struct {
	Hosts          HostControl
	Questions      engine.QuestionAgent
	Remote         *Remote
	Pi             PiModels
	ResolveSession func(session.SessionID) (session.SessionID, error)
}

type Adapter struct {
	cfg       Config
	mu        sync.Mutex
	active    map[int64]*attempt
	title     *titleRequest
	closed    bool
	models    modelLookup
	inventory modelInventory
}

func New(cfg Config) *Adapter {
	if cfg.Pi.Now == nil {
		cfg.Pi.Now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Adapter{cfg: cfg, active: make(map[int64]*attempt),
		models: modelLookup{lifetime: ctx, cancel: cancel}}
}

func (a *Adapter) resolveSession(id session.SessionID) (session.SessionID, error) {
	if id.Path == "" || a.cfg.ResolveSession == nil {
		return id, nil
	}
	return a.cfg.ResolveSession(id)
}

func (a *Adapter) Prepare(ctx context.Context) error { return a.cfg.Hosts.Prepare(ctx) }
func (a *Adapter) Kill(convID int64)                 { a.cfg.Hosts.Kill(convID) }
func (a *Adapter) Maintain()                         { a.cfg.Hosts.Maintain() }
func (a *Adapter) Close() {
	a.mu.Lock()
	a.closed = true
	title := a.title
	if title != nil {
		title.cancel()
	}
	a.mu.Unlock()
	a.models.close()
	if title != nil {
		<-title.done
	}
	a.cfg.Hosts.Close()
}

func (a *Adapter) SetQuestionHandler(fn func(engine.QuestionEvent) error) {
	if a.cfg.Questions != nil {
		a.cfg.Questions.SetQuestionHandler(fn)
	}
}

func (a *Adapter) QuestionPending(key string) bool {
	return a.cfg.Questions != nil && a.cfg.Questions.QuestionPending(key)
}

func (a *Adapter) AnswerQuestions(ctx context.Context, key string, answers map[string][]string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.cfg.Questions == nil {
		return engine.ErrQuestionExpired
	}
	return a.cfg.Questions.AnswerQuestions(ctx, key, answers)
}

func (a *Adapter) register(convID int64, run *attempt) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active[convID] != nil || len(a.active) == maxActive {
		return errors.New("Pi agent already owns this conversation or reached its active limit")
	}
	a.active[convID] = run
	return nil
}

func (a *Adapter) remove(convID int64, run *attempt) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active[convID] == run {
		delete(a.active, convID)
	}
}

func notStarted(ctx context.Context, err error) (engine.TurnOutcome, error) {
	if ctx.Err() != nil {
		return engine.TurnOutcome{}, ctx.Err()
	}
	return engine.TurnOutcome{NotStarted: true, Status: engine.StatusFailed, Error: err.Error()}, nil
}

func uncertain(ctx context.Context, runID string, err error) (engine.TurnOutcome, error) {
	if ctx.Err() != nil {
		return engine.TurnOutcome{CodexTurnID: runID}, ctx.Err()
	}
	return engine.TurnOutcome{CodexTurnID: runID, Unconfirmed: true, Status: engine.StatusUnknown},
		fmt.Errorf("%w: %v", engine.ErrUnknownOutcome, err)
}
