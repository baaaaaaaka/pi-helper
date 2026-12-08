package engine

import (
	"regexp"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/core/commands"
)

type cmdForm = commands.Form

const (
	formText    = commands.Text
	formCommand = commands.Command
	formUnknown = commands.Unknown
	synHelper   = commands.Helper
)

type parsed struct {
	form      cmdForm
	name, arg string
	syntax    commands.Prefix
}

func (p parsed) isCommand() bool { return p.form != formText }

func parseWork(text string) parsed { return parseCommand(commands.ParseWork(text)) }

func parseControl(text string) parsed { return parseCommand(commands.ParseControl(text)) }

func parseCommand(p commands.Parsed) parsed {
	return parsed{form: p.Form, name: string(p.Name), arg: p.Arg, syntax: p.Prefix}
}

func workOnlyName(name string) bool { return commands.WorkOnlyName(commands.Name(name)) }

func isAdvancedHelpArg(arg string) bool { return commands.IsAdvancedHelpArg(arg) }

func looksLikeControlPath(text string) bool { return commands.LooksLikeControlPath(text) }

func stripCodexMention(text string) (string, bool) { return commands.StripPiMention(text) }

var codexMention = regexp.MustCompile(`(?i)(^|[^[:alnum:]_])@pi\b`)

// Canonical command names. Handlers are keyed by these (commands.go).
const (
	cmdQueue          = string(commands.Queue)
	cmdAnswer         = string(commands.Answer)
	cmdHelp           = string(commands.Help)
	cmdStatus         = string(commands.Status)
	cmdStats          = string(commands.Stats)
	cmdClose          = string(commands.Close)
	cmdParkName       = string(commands.Park)
	cmdResume         = string(commands.Resume) // wake a parked chat (`r <id>`)
	cmdRetryName      = string(commands.Retry)
	cmdCancelName     = string(commands.Cancel)
	cmdSendFile       = string(commands.SendFile)
	cmdRenameName     = string(commands.Rename)
	cmdDetails        = string(commands.Details)
	cmdPublishHistory = string(commands.PublishHistory)
	cmdSkillsName     = string(commands.Skills)
	cmdModelName      = string(commands.Model)
	cmdEffortName     = string(commands.Effort)
	cmdDefault        = string(commands.Default)
	cmdSelect         = string(commands.Select)
	cmdWorkspaces     = string(commands.Workspaces)
	cmdWorkspace      = string(commands.Workspace)
	cmdSessions       = string(commands.Sessions)
	cmdOpen           = string(commands.Open)
	cmdPublish        = string(commands.Publish)
	cmdNewName        = string(commands.New)
	cmdAsk            = string(commands.Ask)
	cmdMkdir          = string(commands.Mkdir)
	cmdRestartName    = string(commands.Restart)
	cmdUpdate         = string(commands.Update)
	cmdCodexUpdate    = string(commands.PiUpdate)
	cmdWebhook        = string(commands.Webhook)
	// Commands of the rebuilt core that v0.1.20 did not have.
	cmdUnpause  = string(commands.Unpause)  // lift the breaker (owner 第一级 8)
	cmdFork     = string(commands.Fork)     // SPEC F-WRK-10 / F-CTL-13
	cmdShutdown = string(commands.Shutdown) // owner 2026-11-05 Q4
	cmdList     = string(commands.List)     // the core's session list
)

func splitBody(text string) (string, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ""
	}
	name, arg, ok := strings.Cut(text, " ")
	name = strings.ToLower(strings.TrimSpace(name))
	if !ok {
		return name, ""
	}
	return name, strings.TrimSpace(arg)
}

func restartConfirmed(arg string) bool {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "now", "--now", "restart now", "restart --now", "force", "--force", "restart force", "restart --force":
		return true
	}
	return false
}
