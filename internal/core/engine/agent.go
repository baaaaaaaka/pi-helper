package engine

import (
	"context"
	"errors"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// QuestionAgent delivers native requests and message events from every loaded
// thread, including turns initiated by an attached TUI.
type QuestionAgent interface {
	SetQuestionHandler(func(QuestionEvent) error)
	AnswerQuestions(context.Context, string, map[string][]string) error
	QuestionPending(string) bool
}

type QuestionEvent struct {
	Group            store.QuestionGroup
	Resolved         string
	ThreadID, TurnID string
	Interrupted      bool
	Finished         bool
	Answered         []string
}

var ErrQuestionExpired = errors.New(catalogText("agent.the-question-is-no-longer-pending"))

// Agent runs Pi turns through the host adapter.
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
	// Interrupt asks Pi to stop the running turn of convID.
	Interrupt(ctx context.Context, convID int64) error
	// Kill ends the app-server of convID at once (its running turn is lost).
	Kill(convID int64)
	// Fork forks threadID after lastTurnID ("" = everything) into a new thread.
	Fork(ctx context.Context, convID int64, threadID, lastTurnID, cwd string) (Forked, error)
	// Models lists the models Pi offers.
	Models(ctx context.Context) ([]Model, error)
	// Maintain reaps idle app-servers.
	Maintain()
	// Close ends every app-server (running turns are lost and reconciled at
	// the next start).
	Close()
}

// ErrActiveWriter means another Pi process is writing to this thread.
var ErrActiveWriter = errors.New(catalogText("agent.the-session-is-open-in-another"))

// Forked is the new thread of a fork: its id and, when Pi names it, its
// rollout file (it may already hold a copy of the parent's history, as
// Pi 0.133-0.145 wrote it, or only its own session_meta, as 0.166).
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
	// Started is called once Pi accepted the turn.
	Started func(codexTurnID string)
	// Progress receives commentary.
	Progress func(text string)
	// Compacted is called once per context compaction during the turn.
	Compacted func()
	// Activity is called on any Pi event of the running turn (silence
	// hints and the stall bound, R-19). It must not block.
	Activity func()
	// InputDelivered follows the local adapter's activity callback for the initial input receipt.
	InputDelivered func()
	// Waiting reports a native in-session wait, not a persisted schedule.
	Waiting func(itemID string, duration time.Duration, started bool)
	// Retrying is called when Pi reports an error it retries by itself
	// (a dropped stream it reconnects), with its message and reason code.
	Retrying func(message, code string)
	// Cancelled reports whether the user cancelled the turn. The agent
	// checks it once the turn is registered for Interrupt and before
	// turn/start, so a cancel while Pi is still starting stops the turn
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

// RecoveryAgent confirms the previous managed executor has stopped. This is
// not proof about remote jobs or external side effects; the recovery prompt
// explicitly asks the model to reconcile those before continuing.
type RecoveryAgent interface {
	RecoveryExecutorStopped(convID int64) bool
}

// TurnOutcome is how a turn ended (or what Lookup found).
type TurnOutcome struct {
	// ResumeAfterInterruption marks a transport/process interruption, not a user cancellation.
	ResumeAfterInterruption bool
	CodexTurnID             string
	Status                  string
	Final                   string
	Model                   string // actual model of the final assistant message
	Error                   string
	// Capacity marks a model-capacity failure (retried within 5 minutes).
	Capacity bool
	// ReconnectExhausted marks a terminal network connection failure
	// after Pi's own reconnect attempts. The engine retries it like capacity.
	ReconnectExhausted bool
	// NotStarted: turn/start was rejected; the turn certainly did not run.
	NotStarted bool
	// Unconfirmed distinguishes an absent history result from a definite
	// pre-submission rejection. A model handoff must pause in this case.
	Unconfirmed bool
	// ActiveWriter: another Pi process holds the thread (e.g. the TUI).
	ActiveWriter bool
	// HostCapacity: every local Pi slot was busy before submission.
	HostCapacity bool
	Usage        Usage
	// JoinedNativeRun means the input arrived inside a run opened by the native client.
	JoinedNativeRun bool
	// Progressed: Pi streamed output during the turn (set by the
	// engine). A retryable failure after progress restarts the retry window.
	Progressed bool
}

// Usage is token usage of a turn.
type Usage struct {
	Input, Cached, Output, Reasoning, Total int64
}

// Model is one model offered by Pi.
type Model struct {
	ID            string
	DisplayName   string
	ContextWindow int64
	Default       bool
	Efforts       []string
	Effort        string
}

// ErrRestart is returned by Run when the owner asked for a helper restart
// (`helper restart`); the caller starts the helper again on the same state
// (the service exits with code 75).
var ErrRestart = errors.New("engine: restart requested")

// ErrUnknownOutcome means the turn's end was not observed.
var ErrUnknownOutcome = errors.New("engine: turn outcome unknown")

// Transcriber turns a voice attachment into text (ASR). Implementations
// live outside the engine; nil disables voice.
//
// An error wrapping ErrTranscribeLater keeps the attachment pending (and
// the turn waiting) for a later pass, e.g. while the recognizer is still
// being installed. An error with a UserText() string method supplies the
// reason shown to the owner and to Pi; it must carry no paths.
type Transcriber interface {
	Transcribe(ctx context.Context, path string) (string, error)
}

// ErrTranscribeLater: the transcriber cannot run yet; try again later.
var ErrTranscribeLater = errors.New("engine: transcription not ready yet")

// SteeringAgent can append input to an exact running turn. ErrSteerExpired
// means the target was unavailable and no input was submitted. Other errors
// are never replayed.
type SteeringAgent interface {
	Steer(context.Context, TurnRequest, string) error
	CurrentTurn(int64, string) string
}

var ErrSteerExpired = errors.New(catalogText("agent.steering-target-unavailable"))

// SteerObserver reads the original submission without resuming or changing
// the native thread. A missing message is conclusive for scheduling only
// once the target turn is known to be terminal.
type SteerObserver interface {
	ObserveSteer(ctx context.Context, conv int64, thread, client, target string) (deliveredTurn string, terminal bool, err error)
}

// ErrBackendUncertain preserves shared native work after a transport failure.
var ErrBackendUncertain = errors.New(catalogText("agent.shared-codex-connection-lost-input-outcome"))

// InputRejected is a definite rejection: no input was accepted.
type InputRejected struct{ Reason string }

func (e *InputRejected) Error() string { return e.Reason }

// TranscriptAgent records completed commentary before Run returns. Its durable
// rollout is the sole source of progress when the work chat has a mirror.
type TranscriptAgent interface{ TranscriptProgress() bool }

// TitleAgent cancels best-effort naming when the owner takes control.
type TitleAgent interface{ CancelTitle(int64) }

// TurnInfo describes observed model settings. Goal state is reserved for a later version.
type TurnInfo struct {
	Model, Effort, Tier string
}

// ModelInfoAgent reports the effective settings of an existing session.
type ModelInfoAgent interface {
	Info(convID int64, threadID string) TurnInfo
}
