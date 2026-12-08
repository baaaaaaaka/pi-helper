package engine

import (
	"context"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/core/catalog"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// The command table: one handler per canonical command name (parse.go)
// and chat kind. A later batch implements a command by replacing its hook
// here; the grammar stays in parse.go.

// cmdHandler runs one parsed command. cs is the conversation the command
// came from (the control chat for control commands).
type cmdHandler func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed)

// workCommands maps a work-chat command to its handler.
var workCommands = map[string]cmdHandler{
	cmdAnswer: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) { e.cmdAnswer(ctx, j, p.arg) },
	cmdQueue: func(e *Engine, _ context.Context, j cmdJob, _ *convState, _ parsed) {
		e.reply(j, catalogText("cmdtable.usage-helper-queue-prompt-attachments-are"), nil)
	},
	cmdHelp: func(e *Engine, _ context.Context, j cmdJob, _ *convState, p parsed) {
		if isAdvancedHelpArg(p.arg) {
			e.reply(j, sessionAdvancedHelpText, nil)
			return
		}
		e.reply(j, sessionHelpText, nil)
	},
	cmdStatus: func(e *Engine, _ context.Context, j cmdJob, cs *convState, _ parsed) {
		e.reply(j, e.workStatus(cs), nil)
	},
	cmdStats:    func(e *Engine, ctx context.Context, j cmdJob, cs *convState, _ parsed) { e.cmdStats(ctx, j, cs) },
	cmdClose:    func(e *Engine, _ context.Context, j cmdJob, cs *convState, _ parsed) { e.cmdCloseChat(j, cs) },
	cmdParkName: func(e *Engine, _ context.Context, j cmdJob, cs *convState, p parsed) { e.cmdParkPolicy(j, cs, p.arg) },
	cmdResume: func(e *Engine, _ context.Context, j cmdJob, cs *convState, p parsed) {
		if p.arg != "" {
			e.cmdWake(j, p.arg) // `helper resume <session>` (v0.1.20)
			return
		}
		// The rebuilt core's `helper resume` lifted the breaker; without a
		// session it still does (`helper unpause`).
		e.cmdUnpause(j, cs)
	},
	cmdUnpause: func(e *Engine, _ context.Context, j cmdJob, cs *convState, _ parsed) { e.cmdUnpause(j, cs) },
	cmdRetryName: func(e *Engine, _ context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdRetry(j, cs, firstLower(p.arg))
	},
	cmdCancelName: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdCancel(ctx, j, cs, firstLower(p.arg))
	},
	cmdGoalName: func(e *Engine, _ context.Context, j cmdJob, _ *convState, _ parsed) {
		e.cmdGoal(j)
	},
	cmdRenameName: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdRename(ctx, j, cs, p.arg)
	},
	cmdSkillsName: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdSkills(ctx, j, cs, p.arg)
	},
	// `model …` / `effort …` (modelcmds.go, batch B).
	cmdModelName: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdModelChat(ctx, j, cs, p.arg)
	},
	cmdEffortName: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdEffortChat(ctx, j, cs, p.arg)
	},
	cmdDefault: func(e *Engine, _ context.Context, j cmdJob, _ *convState, _ parsed) {
		e.reply(j, textWorkDefault, nil)
	},
	cmdFork: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, _ parsed) { e.cmdFork(ctx, j, cs) },
	cmdRestartName: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) {
		e.cmdRestart(ctx, j, strings.ToLower(p.arg)) // restart.go (batch E)
	},
	cmdShutdown: func(e *Engine, _ context.Context, j cmdJob, _ *convState, _ parsed) {
		e.reply(j, textShutdownControlOnly, nil)
	},
	// `helper file <path>` (F-RND-10, batch E: sendfile.go).
	cmdSendFile: func(e *Engine, _ context.Context, j cmdJob, cs *convState, p parsed) { e.cmdSendFile(j, cs, p.arg) },
	// Batch A: `helper details`, `helper publish-history` (dashboard.go, import.go).
	cmdDetails: func(e *Engine, _ context.Context, j cmdJob, cs *convState, _ parsed) {
		e.reply(j, e.sessionDetails(cs.id), nil)
	},
	cmdPublishHistory: func(e *Engine, _ context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdPublishHistory(j, cs, p.arg)
	},
}

// controlCommands maps a control-chat command to its handler.
var controlCommands = map[string]cmdHandler{
	cmdAnswer: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) { e.cmdAnswer(ctx, j, p.arg) },
	cmdHelp: func(e *Engine, _ context.Context, j cmdJob, _ *convState, p parsed) {
		if isAdvancedHelpArg(p.arg) {
			e.reply(j, controlAdvancedHelpText, nil)
			return
		}
		e.reply(j, controlHelpText, nil)
	},
	cmdList:     func(e *Engine, _ context.Context, j cmdJob, _ *convState, _ parsed) { e.reply(j, e.listText(), nil) },
	cmdNewName:  func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) { e.cmdNew(ctx, j, p.arg) },
	cmdParkName: func(e *Engine, _ context.Context, j cmdJob, cs *convState, p parsed) { e.cmdParkPolicy(j, cs, p.arg) },
	cmdRenameName: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) {
		e.cmdRename(ctx, j, nil, p.arg)
	},
	cmdResume: func(e *Engine, _ context.Context, j cmdJob, _ *convState, p parsed) {
		if p.arg == "" {
			e.reply(j, catalogText("cmdtable.usage-r-session-number"), nil) // v0.1.20
			return
		}
		e.cmdWake(j, p.arg)
	},
	cmdRestartName: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) {
		e.cmdRestart(ctx, j, strings.ToLower(p.arg)) // restart.go (batch E)
	},
	cmdShutdown: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, _ parsed) { e.cmdShutdown(ctx, j) },
	cmdUpdate: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) {
		e.cmdHelperUpdate(ctx, j, p.arg)
	},
	cmdCodexUpdate: func(e *Engine, _ context.Context, j cmdJob, _ *convState, p parsed) { e.cmdCodexUpdate(j, p.arg) },
	cmdFork: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) {
		target := e.findLabel(p.arg)
		if target == nil {
			e.reply(j, catalogText("cmdtable.usage-fork-session-for-example-fork"), nil)
			return
		}
		e.cmdFork(ctx, j, target)
	},
	cmdStats: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, _ parsed) { e.cmdStats(ctx, j, nil) },
	cmdSkillsName: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdSkills(ctx, j, cs, p.arg)
	},
	// `model …` / `effort …` (modelcmds.go, batch B).
	cmdModelName: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdModelChat(ctx, j, cs, p.arg)
	},
	cmdEffortName: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdEffortChat(ctx, j, cs, p.arg)
	},
	cmdCancelName: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdControlCancel(ctx, j, cs, p.arg) // the control chat's Pi questions (control_qa.go)
	},
	cmdDefault: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) {
		e.cmdDefaultControl(ctx, j, p.arg) // global defaults (defaults.go, batch B)
	},
	// Batch A: the workspace / session dashboard, `continue`, `open`,
	// `details`, `status`, `mkdir` (dashboard.go, import.go).
	cmdSelect:     func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) { e.cmdSelect(ctx, j, p.arg) },
	cmdWorkspaces: func(e *Engine, _ context.Context, j cmdJob, _ *convState, _ parsed) { e.cmdWorkspaces(j) },
	cmdWorkspace: func(e *Engine, _ context.Context, j cmdJob, _ *convState, p parsed) {
		e.cmdWorkspaceSessions(j, p.arg)
	},
	cmdSessions: func(e *Engine, _ context.Context, j cmdJob, _ *convState, p parsed) {
		e.cmdWorkspaceSessions(j, p.arg)
	},
	cmdStatus: func(e *Engine, _ context.Context, j cmdJob, _ *convState, _ parsed) {
		e.reply(j, e.activeChatsText(), nil)
	},
	cmdOpen:    func(e *Engine, _ context.Context, j cmdJob, _ *convState, p parsed) { e.cmdOpen(j, p.arg) },
	cmdPublish: func(e *Engine, ctx context.Context, j cmdJob, _ *convState, p parsed) { e.cmdContinue(ctx, j, p.arg) },
	cmdMkdir:   func(e *Engine, _ context.Context, j cmdJob, _ *convState, p parsed) { e.cmdMkdir(j, p.arg) },
	cmdDetails: func(e *Engine, _ context.Context, j cmdJob, _ *convState, p parsed) { e.cmdDetails(j, p.arg) },
	// `ask <question>` is a question for Pi (control_qa.go); a bare
	// `ask` gets here.
	cmdAsk: func(e *Engine, _ context.Context, j cmdJob, _ *convState, _ parsed) {
		e.reply(j, catalogText("cmdtable.usage-ask-question"), nil)
	},
	cmdWebhook: func(e *Engine, ctx context.Context, j cmdJob, cs *convState, p parsed) {
		e.cmdWebhook(ctx, j, cs, p.arg) // Workflow webhooks (webhook.go, batch B)
	},
}

// hook answers a command a later batch implements. It is never sent to
// Pi.
func hook(display string) cmdHandler {
	return func(e *Engine, _ context.Context, j cmdJob, _ *convState, _ parsed) {
		e.reply(j, textNotAvailable(display), nil)
	}
}

func textNotAvailable(display string) string {
	return catalogText(catalog.Unavailable, display)
}

func firstLower(arg string) string {
	f := strings.Fields(strings.ToLower(arg))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// runControl runs a control-chat command.
func (e *Engine) runControl(ctx context.Context, j cmdJob, cs *convState) {
	p := parseControl(j.text)
	defer e.dashConsume(p) // batch A: the numbered list lasts one command (dashboard.go)
	switch p.form {
	case formCommand:
		if h := controlCommands[p.name]; h != nil {
			h(e, ctx, j, cs, p)
			return
		}
	case formText:
		if looksLikeControlPath(j.text) { // batch A: v0.1.20's path hint (B:4775)
			e.reply(j, pathHintText(j.text), nil)
			return
		}
		// Questions for Pi never get here (control_qa.go); empty text
		// does (v0.1.20 runControlFallback: the help).
		e.reply(j, controlHelpText, nil)
		return
	}
	e.reply(j, unknownControlText(p, j.text), nil)
}

// runWork runs a work-chat command. The text is parsed as admission did
// (classify), with the @pi mention removed.
func (e *Engine) runWork(ctx context.Context, j cmdJob, cs *convState) {
	text, _ := stripCodexMention(j.text)
	p := parseWork(text)
	if p.form == formCommand {
		if h := workCommands[p.name]; h != nil {
			h(e, ctx, j, cs, p)
			return
		}
	}
	e.reply(j, unknownWorkText(p), nil)
}

// unknownControlText is v0.1.20's unknownControlCommandMessage (B:5271).
func unknownControlText(p parsed, text string) string {
	switch {
	case p.name == "":
		return controlHelpText
	case p.syntax == synHelper && workOnlyName(p.name):
		return textWrongChat
	}
	if strings.Contains(p.name, "/") || strings.HasPrefix(p.name, ".") {
		return pathHintText(text) // batch A: controlPathHintMessage
	}
	return catalogText(catalog.UnknownControl, p.name, controlHelpText)
}

// unknownWorkText is v0.1.20's unknownWorkCommandMessage (B:7387).
func unknownWorkText(p parsed) string {
	if p.name == "" {
		return sessionHelpText
	}
	return catalogText(catalog.UnknownWork, p.name, sessionHelpText)
}

// cmdCloseChat closes a work chat (`helper close`, v0.1.20 B:8007): it is
// no longer read and starts no request. A running request finishes and its
// answer is posted; queued requests are cancelled without a notice (the
// chat said it no longer responds).
func (e *Engine) cmdCloseChat(j cmdJob, cs *convState) {
	e.mu.Lock()
	var runningID int64
	if cs.running != nil {
		runningID = cs.running.turnID
	}
	e.mu.Unlock()
	e.reply(j, textSessionClosed, func(tx *store.Tx) error {
		open, err := tx.OpenTurnsOf(cs.id)
		if err != nil {
			return err
		}
		for _, tr := range open {
			if tr.State == store.TurnQueued && tr.ID != runningID {
				if err := tx.FinishTurn(tr.ID, store.TurnCancelled, "chat closed", nil); err != nil {
					return err
				}
			}
		}
		if sw, yes, err := tx.ModelSwitch(cs.id); err != nil {
			return err
		} else if yes {
			if err = tx.EndModelSwitch(cs.id, sw.SourceTurn, sw.SourceAttempt); err != nil {
				return err
			}
		}
		if err := tx.Close(cs.id); err != nil {
			return err
		}
		_, err = e.refresh(tx, cs.id)
		return err
	})
}

var (
	textSessionClosed       = catalogText("cmdtable.text-session-closed")
	textWrongChat           = catalogText("cmdtable.text-wrong-chat")
	textWorkDefault         = catalogText("cmdtable.text-work-default")
	textShutdownControlOnly = catalogText("cmdtable.text-shutdown-control-only")
	textBareMention         = catalogText("cmdtable.text-bare-mention")
	textCoworkerCommand     = catalogText("cmdtable.text-coworker-command")
	textCoworkerAccepted    = catalogText("cmdtable.text-coworker-accepted")
)

var (
	controlHelpText         = catalogText(catalog.ControlHelp)
	controlAdvancedHelpText = catalogText(catalog.ControlAdvancedHelp)
	sessionHelpText         = catalogText(catalog.WorkHelp)
	sessionAdvancedHelpText = catalogText(catalog.WorkAdvancedHelp)
)
