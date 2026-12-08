// Package commands parses the cxp chat grammar adapted for Pi.
package commands

import (
	"regexp"
	"strconv"
	"strings"
)

// A chat message fits within the upstream read budget. Oversized inputs
// remain ordinary text, with no command side effects.
const maxInputBytes = 64 << 20

// Prefix identifies the command prefix in the input.
type Prefix int

const (
	NoPrefix Prefix = iota
	Slash           // /x
	Bang            // !x
	Pi              // pi x
	Helper          // helper x, assistant x, pi-helper x
)

// Form is what a message is to the command dispatcher.
type Form int

const (
	// Text is not a command: a prompt in a work chat, a question for
	// Pi in the control chat.
	Text Form = iota
	// Command is a known command (name is its canonical name).
	Command
	// Unknown is a command form with an unknown or removed name (name
	// is the name as typed): answered with the unknown-command text.
	Unknown
)

// Parsed describes an input message.
type Parsed struct {
	Form   Form
	Name   Name   // canonical name (Command) or the typed name (Unknown)
	Arg    string // the argument, trimmed, original case
	Prefix Prefix
}

// Name is a canonical command name or the token of an unknown command.
type Name string

// Canonical command names for the dispatcher.
const (
	Queue          Name = "queue"
	Answer         Name = "answer"
	Help           Name = "help"
	Status         Name = "status"
	Stats          Name = "stats"
	Close          Name = "close"
	Park           Name = "park"
	Resume         Name = "resume" // wake a parked chat (`r <id>`)
	Retry          Name = "retry"
	Cancel         Name = "cancel"
	SendFile       Name = "send-file"
	Rename         Name = "rename"
	Details        Name = "details"
	PublishHistory Name = "publish-history"
	Skills         Name = "skills"
	Model          Name = "model"
	Effort         Name = "effort"
	Default        Name = "default"
	Select         Name = "select"
	Workspaces     Name = "workspaces"
	Workspace      Name = "workspace"
	Sessions       Name = "sessions"
	Open           Name = "open"
	Publish        Name = "publish"
	New            Name = "new"
	Ask            Name = "ask"
	Mkdir          Name = "mkdir"
	Restart        Name = "restart"
	Update         Name = "update"
	PiUpdate       Name = "pi-update"
	Webhook        Name = "webhook"
	// Commands of the rebuilt core that v0.1.20 did not have.
	Unpause  Name = "unpause"  // lift the breaker (owner 第一级 8)
	Fork     Name = "fork"     // SPEC F-WRK-10 / F-CTL-13
	Shutdown Name = "shutdown" // owner 2026-11-05 Q4
	Goal     Name = "goal"     // reserved, UX-DIFF R9
	List     Name = "list"     // the core's session list
)

// removedNames are the commands the owner removed (DECISIONS 第一级 4 /
// 定稿 删除: `helper restore-thread`, `helper reload`, beacon). With any
// prefix, and bare, they get the unknown-command reply; they never reach
// Pi (scenario DELETED-CMDS).
func removedNames(name string) bool {
	switch name {
	case "restore-thread", "restore", "rs", "reload", "beacon":
		return true
	}
	return false
}

// splitBody splits "name rest" into the lower-case name and the trimmed
// rest (v0.1.20 splitDashboardCommandBody).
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

// splitPrefix finds the command prefix (v0.1.20 splitDashboardCommand).
func splitPrefix(text string) (name, arg string, syn Prefix, ok bool) {
	text = strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(text, "/"):
		name, arg = splitBody(strings.TrimPrefix(text, "/"))
		return name, arg, Slash, true
	case strings.HasPrefix(text, "!"):
		name, arg = splitBody(strings.TrimPrefix(text, "!"))
		return name, arg, Bang, true
	}
	word, rest, _ := strings.Cut(text, " ")
	switch strings.TrimSuffix(strings.ToLower(strings.TrimSpace(word)), ":") {
	case "pi":
		syn = Pi
	case "helper", "assistant", "pi-helper":
		syn = Helper
	default:
		return "", "", NoPrefix, false
	}
	name, arg = splitBody(rest)
	return name, arg, syn, true
}

// IsAdvancedHelpArg identifies the aliases for the full help text.
func IsAdvancedHelpArg(arg string) bool {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "advanced", "all", "more", "full":
		return true
	}
	return false
}

// listAlias turns bare `models` / `efforts` into their list form (v0.1.20
// dashboardCommandArgumentAlias).
func listAlias(name string, canon Name, arg string) string {
	if strings.TrimSpace(arg) == "" && (name == "models" || name == "efforts") && (canon == Model || canon == Effort) {
		return "list"
	}
	return arg
}

// ParseWork parses a work-chat message (v0.1.20 parseWorkChatCommand).
// In a chat with other people the caller strips the @pi mention first.
func ParseWork(text string) Parsed {
	if len(text) > maxInputBytes {
		return Parsed{}
	}
	t := strings.TrimSpace(text)
	if t == "" {
		return Parsed{}
	}
	name, arg := splitBody(t)
	if canon := workBare(name); canon != "" {
		if canon != Help || arg == "" || IsAdvancedHelpArg(arg) {
			return Parsed{Form: Command, Name: canon, Arg: listAlias(name, canon, arg)}
		}
	} else if name == "beacon" {
		return Parsed{Form: Unknown, Name: Name(name), Arg: arg} // bare in v0.1.20, removed
	}
	name, arg, syn, ok := splitPrefix(t)
	if !ok {
		return Parsed{}
	}
	return parseWorkPrefixed(name, arg, syn)
}

func parseWorkPrefixed(name, arg string, syn Prefix) Parsed {
	if removedNames(name) {
		return Parsed{Form: Unknown, Name: Name(name), Arg: arg, Prefix: syn}
	}
	canon := workNatural(name)
	if syn == Pi && (canon == Answer || canon == Goal) {
		return Parsed{Prefix: syn}
	}
	if canon == "" && (syn == Slash || syn == Bang || syn == Pi) {
		canon = workShort(name)
	}
	if canon == "" {
		if syn == Bang {
			return Parsed{Form: Unknown, Name: Name(name), Arg: arg, Prefix: syn}
		}
		return Parsed{Prefix: syn} // `/x`, `pi x`, `helper x`: a prompt
	}
	return Parsed{Form: Command, Name: canon, Arg: listAlias(name, canon, arg), Prefix: syn}
}

// ParseControl parses a control-chat message (v0.1.20
// ParseDashboardCommand, ChatScopeControl).
func ParseControl(text string) Parsed {
	if len(text) > maxInputBytes {
		return Parsed{}
	}
	t := strings.TrimSpace(text)
	if t == "" {
		return Parsed{}
	}
	if n, err := strconv.Atoi(t); err == nil && n > 0 && t[0] >= '0' && t[0] <= '9' {
		return Parsed{Form: Command, Name: Select, Arg: t}
	}
	name, arg := splitBody(t)
	if canon := controlWorkspace(name, arg); canon != "" {
		return Parsed{Form: Command, Name: canon, Arg: listAlias(name, canon, arg)}
	} else if removedNames(name) {
		return Parsed{Form: Unknown, Name: Name(name), Arg: arg}
	}
	name, arg, syn, ok := splitPrefix(t)
	if !ok {
		return Parsed{} // a question for Pi
	}
	return parseControlPrefixed(name, arg, syn)
}

func parseControlPrefixed(name, arg string, syn Prefix) Parsed {
	if removedNames(name) {
		return Parsed{Form: Unknown, Name: Name(name), Arg: arg, Prefix: syn}
	}
	cmd := func(canon Name) Parsed {
		return Parsed{Form: Command, Name: canon, Arg: listAlias(name, canon, arg), Prefix: syn}
	}
	if name == string(Answer) && syn != Pi {
		return cmd(Answer)
	}
	if canon := controlAdmin(syn, name, arg); canon != "" {
		p := cmd(canon)
		if canon == PiUpdate {
			p.Arg = strings.TrimSpace(name + " " + arg) // PiUpdate reads "update now"
		}
		if name == "service" {
			_, p.Arg = splitBody(arg) // `helper service restart now`
		}
		return p
	}
	if syn == Slash || syn == Bang {
		canon := controlShort(name, arg)
		if canon == "" {
			return Parsed{Form: Unknown, Name: Name(name), Arg: arg, Prefix: syn}
		}
		return cmd(canon)
	}
	return parseControlWord(name, arg, syn)
}

func parseControlWord(name, arg string, syn Prefix) Parsed {
	// `pi x` / `helper x` (v0.1.20 prefixedControlNaturalCommandName):
	// the natural names, only with an explicit argument. `pi` does not
	// reach the rebuilt core's own commands (`pi restart` is a question).
	canon := controlWorkspace(name, arg)
	if syn == Pi {
		switch name {
		case "pub":
			canon = Publish
		case "wd":
			canon = Workspace
		}
	}
	if syn == Pi && coreControlExtra(name) {
		canon = ""
	}
	if canon != "" && controlArgExplicit(canon, arg) {
		return Parsed{Form: Command, Name: canon, Arg: listAlias(name, canon, arg), Prefix: syn}
	}
	if syn == Helper && WorkOnlyName(Name(name)) && !casualCancel(name, arg) {
		return Parsed{Form: Unknown, Name: Name(name), Arg: arg, Prefix: syn} // ⚠️ Wrong chat
	}
	return Parsed{Prefix: syn} // a question for Pi
}

func controlShort(name, arg string) Name {
	switch name {
	case "p", "pub":
		return Publish
	case "wd":
		return Workspace
	}
	return controlWorkspace(name, arg)
}

func controlWorkspace(name, arg string) Name {
	canon := controlNatural(name)
	if canon == Workspaces && arg != "" && !pluralListName(name) {
		return Workspace
	}
	return canon
}

func casualCancel(name, arg string) bool {
	return (name == "cancel" || name == "stop") && !cancelArgExplicit(arg)
}

func controlCancel(syn Prefix, name, arg string) bool {
	if name != "cancel" && name != "stop" {
		return false
	}
	switch syn {
	case Slash, Bang:
		return true
	case Helper:
		return cancelArgExplicit(arg)
	}
	return false
}

// controlAdmin is v0.1.20's codex-update / controlAdminCommandName /
// controlCancelCommandName: the prefixed admin forms, checked before the
// natural names.
func controlAdmin(syn Prefix, name, arg string) Name {
	switch {
	case syn == Pi && (name == "update" || name == "upgrade"):
		if arg == "" || strings.EqualFold(arg, "now") {
			return PiUpdate
		}
	case controlCancel(syn, name, arg):
		return Cancel
	case syn == Helper:
		return helperAdmin(name, arg)
	}
	return ""
}

func helperAdmin(name, arg string) Name {
	switch {
	case name == "restart" || name == "reboot":
		if arg == "" || restartConfirmed(arg) {
			return Restart
		}
	case name == "update" || name == "upgrade":
		if _, _, ok := parseUpdateArg(arg); arg == "" || ok {
			return Update
		}
	case name == "webhook" || name == "workflow":
		if webhookArgExplicit(arg) {
			return Webhook
		}
	case name == "service":
		return controlService(arg)
	}
	return ""
}

func controlService(arg string) Name {
	sub, rest := splitBody(arg)
	switch sub {
	case "restart", "reboot":
		if rest == "" || restartConfirmed(arg) {
			return Restart
		}
	case "update", "upgrade":
		if _, _, ok := parseUpdateArg(arg); rest == "" || ok {
			return Update
		}
	}
	return ""
}

// restartConfirmed is v0.1.20's helperRestartConfirmed.
func restartConfirmed(arg string) bool {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "now", "--now", "restart now", "restart --now", "force", "--force", "restart force", "restart --force":
		return true
	}
	return false
}

func pluralListName(name string) bool {
	switch name {
	case "projects", "workspaces", "workdirs", "dirs":
		return true
	}
	return false
}

// controlArgExplicit is v0.1.20's prefixedControlCommandArgLooksExplicit.
func controlArgExplicit(canon Name, arg string) bool {
	arg = strings.TrimSpace(arg)
	switch canon {
	case Help:
		return arg == "" || IsAdvancedHelpArg(arg)
	case Skills, Model, Effort, Default,
		Workspace, Open, Park, Resume, Publish, New, Ask, Mkdir, Rename, Details,
		Fork:
		return true
	}
	return arg == ""
}

// cancelArgExplicit is v0.1.20's helperCancelCommandArgLooksExplicit.
func cancelArgExplicit(arg string) bool {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return true
	}
	first, rest := splitBody(arg)
	switch {
	case first == "last" || first == "all":
		return true
	case (first == "queued" || first == "running") && rest == "":
		return true
	}
	return strings.HasPrefix(first, "turn:") || strings.HasPrefix(first, "turn-")
}

// webhookArgExplicit is v0.1.20's helperWebhookCommandArgLooksExplicit.
func webhookArgExplicit(arg string) bool {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return true
	}
	name, rest := splitBody(arg)
	switch name {
	case "help", "?", "setup", "guide", "start", "status", "st", "off", "disable", "disabled", "test":
		return rest == ""
	case "set", "url", "enable":
		return strings.Contains(rest, "://")
	}
	return strings.Contains(arg, "://")
}

// WorkOnlyName reports whether a name after `helper` belongs to a work chat (v0.1.20
// helperPrefixedControlNameIsWorkOnly :154 / isWorkOnlyHelperCommand
// B:7330; the removed restore-thread is not). A bare `helper stats` is the
// rebuilt core's control stats (F-STA-1) and never gets here; `helper
// stats <arg>` does, as in v0.1.20.
func WorkOnlyName(name Name) bool {
	switch name {
	case "close", "retry", "cancel", "stop", "send-file", "send-image", "file", "image",
		"publish-history", "sync-history", "import-history", "stats", "usage", "tokens", "goal", "queue":
		return true
	}
	return false
}

// piMention is v0.1.20's codexPlainMentionPattern.
var piMention = regexp.MustCompile(`(?i)(^|[^[:alnum:]_])@pi\b`)

// StripPiMention removes the @pi mentions of a message (v0.1.20
// StripPiMentionFromText) and reports whether there was one.
func StripPiMention(text string) (string, bool) {
	if len(text) > maxInputBytes || !piMention.MatchString(text) {
		return text, false
	}
	return strings.Join(strings.Fields(piMention.ReplaceAllString(text, "$1")), " "), true
}

// LooksLikeControlPath is v0.1.20's LooksLikeControlPath (B:7343).
func LooksLikeControlPath(text string) bool {
	if len(text) > maxInputBytes {
		return false
	}
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsAny(text, "\r\n") {
		return false
	}
	switch {
	case strings.HasPrefix(text, "./"), strings.HasPrefix(text, "../"), strings.HasPrefix(text, "~/"):
		return true
	case len(text) >= 3 && (text[0] >= 'A' && text[0] <= 'Z' || text[0] >= 'a' && text[0] <= 'z') && text[1] == ':' && (text[2] == '\\' || text[2] == '/'):
		return true
	}
	return false
}
