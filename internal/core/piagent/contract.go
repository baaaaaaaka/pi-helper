package piagent

import (
	"context"
	"errors"
	"time"
)

// The engine types remain local until M07a can provide their shared definitions.
type QuestionAgent interface {
	SetQuestionHandler(func(QuestionEvent) error)
	AnswerQuestions(context.Context, string, map[string][]string) error
	QuestionPending(string) bool
}

type QuestionEvent struct {
	Group            QuestionGroup
	Resolved         string
	ThreadID, TurnID string
	Interrupted      bool
	Finished         bool
	Answered         []string
}

var ErrQuestionExpired = errors.New("the question is no longer pending")

// Agent runs Codex turns. The engine knows nothing about app-server
// processes; internal/core/codexagent implements Agent over
// internal/core/codex.
type Agent interface {
	// Prepare runs once at startup, before any reconciliation: it kills
	// (or confirms dead) every app-server a previous helper process left
	// behind, so no old server can still change a turn.
	Prepare(ctx context.Context) error
	// Run executes one turn and blocks until it ends. It returns
	// ErrUnknownOutcome when the turn may have started but its end was not
	// observed (server died); the engine then reconciles with Lookup.
	// A ctx error means the engine is shutting down: the engine records
	// nothing and reconciles at the next start.
	Run(ctx context.Context, req TurnRequest, hooks TurnHooks) (TurnOutcome, error)
	// Lookup finds the turn whose user message carries turnKey on threadID.
	Lookup(ctx context.Context, convID int64, threadID, turnKey string) (TurnOutcome, bool, error)
	// Interrupt asks Codex to stop the running turn of convID.
	Interrupt(ctx context.Context, convID int64) error
	// Kill ends the app-server of convID at once (its running turn is lost).
	Kill(convID int64)
	// Fork forks threadID after lastTurnID ("" = everything) into a new thread.
	Fork(ctx context.Context, convID int64, threadID, lastTurnID, cwd string) (Forked, error)
	// Models lists the models Codex offers.
	Models(ctx context.Context) ([]Model, error)
	// Maintain reaps idle app-servers.
	Maintain()
	// Close ends every app-server (running turns are lost and reconciled at
	// the next start).
	Close()
}

type Forked struct {
	ThreadID string
	Path     string
}

// TurnRequest is one turn to run.
type TurnRequest struct {
	GenerateTitle bool   // only a newly created ordinary Teams work thread
	TitleText     string // unwrapped first user request
	Queue         bool
	ConvID        int64
	ThreadID      string // "" starts a new thread (reported through ThreadStarted first)
	Cwd           string
	Model         string
	Effort        string
	TurnKey       string // sent as clientUserMessageId
	Text          string
	Images        []string
}

// TurnHooks observe a running turn.
type TurnHooks struct {
	// ThreadStarted is called with a new thread id before turn/start; the
	// turn does not start unless it returns nil (the binding must be
	// durable first so a restart continues the same thread).
	ThreadStarted func(threadID string) error
	Title         func(context.Context, func(context.Context) (string, error)) error // serialize saving a generated name with manual renames
	Ready         func()                                                             // backend state changed; pending input may now steer
	// Started is called once Codex accepted the turn.
	Started func(codexTurnID string)
	// Progress receives commentary.
	Progress func(text string)
	// Compacted is called once per context compaction during the turn.
	Compacted func()
	// Activity is called on any Codex event of the running turn (silence
	// hints and the stall bound, R-19). It must not block.
	Activity func()
	// Waiting reports a native in-session wait, not a persisted schedule.
	Waiting func(itemID string, duration time.Duration, started bool)
	// Retrying is called when Codex reports an error it retries by itself
	// (a dropped stream it reconnects), with its message and reason code.
	Retrying func(message, code string)
	// Cancelled reports whether the user cancelled the turn. The agent
	// checks it once the turn is registered for Interrupt and before
	// turn/start, so a cancel while Codex is still starting stops the turn
	// before it runs.
	Cancelled func() bool
}

// Turn statuses reported by the agent.
const (
	StatusCompleted   = "completed"
	StatusFailed      = "failed"
	StatusInterrupted = "interrupted"
	StatusInProgress  = "inProgress"
	StatusUnknown     = "unknown"
)

// TurnOutcome is how a turn ended (or what Lookup found).
type TurnOutcome struct {
	// ResumeAfterInterruption marks a transport/process interruption, not a user cancellation.
	ResumeAfterInterruption bool
	CodexTurnID             string
	Status                  string
	Final                   string
	Error                   string
	// Capacity marks a model-capacity failure (retried within 5 minutes).
	Capacity bool
	// ReconnectExhausted marks a terminal network connection failure
	// after Codex's own reconnect attempts. The engine retries it like capacity.
	ReconnectExhausted bool
	// NotStarted: turn/start was rejected; the turn certainly did not run.
	NotStarted bool
	// Unconfirmed distinguishes an absent history result from a definite
	// pre-submission rejection. A model handoff must pause in this case.
	Unconfirmed bool
	// ActiveWriter: another Codex process holds the thread (e.g. the TUI).
	ActiveWriter bool
	Usage        Usage
	// Progressed: Codex streamed output during the turn (set by the
	// engine). A retryable failure after progress restarts the retry window.
	Progressed bool
}

// Usage is token usage of a turn.
type Usage struct {
	Input, Cached, Output, Reasoning, Total int64
}

// Model is one model offered by Codex.
type Model struct {
	ID          string
	DisplayName string
	Default     bool
	Efforts     []string
	Effort      string
}

// ErrUnknownOutcome means the turn's end was not observed.
var ErrUnknownOutcome = errors.New("engine: turn outcome unknown")

type QuestionGroup struct {
	Key, ThreadID, TurnID, State string
	ConvID, Deadline, CreatedAt  int64
	Async, Blocking              bool
	Questions                    []Question
}

type Question struct {
	ID              int64
	NativeID, Title string
	Secret          bool
	Answer          *string
	Skipped         bool
	Submitted       bool
	InboundID       int64
	Options         []QuestionOption
}

type QuestionOption struct{ Label, Description string }
