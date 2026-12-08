package commands

// controlNatural: the control chat's names, bare or after a prefix
// (v0.1.20 controlNaturalCommandName, plus the core's own commands).
func controlNatural(name string) Name {
	switch name {
	case "p", "proj", "projects", "project", "workspaces", "workdirs", "dirs":
		return Workspaces
	case "w", "ws", "workspace", "workdir", "dir":
		return Workspace
	case "s", "sessions", "session", "history":
		return Sessions
	case "o", "open":
		return Open
	case "park":
		return Park
	case "r", "resume", "unpark", "wake":
		return Resume
	case "c", "continue", "publish", "import":
		return Publish
	case "n", "new", "create":
		return New
	case "q", "ask", "question":
		return Ask
	case "m", "mkdir", "folder":
		return Mkdir
	}
	return controlSettings(name)
}

func controlSettings(name string) Name {
	switch name {
	case "rn", "rename":
		return Rename
	case "d", "details", "detail":
		return Details
	case "", "h", "help", "menu", "?":
		return Help
	case "st", "status":
		return Status
	case "skills", "skill":
		return Skills
	case "model", "models", "model-profile", "model-profiles", "profiles":
		return Model
	case "effort", "efforts", "reasoning-effort", "thinking-effort", "thinking":
		return Effort
	case "default", "defaults":
		return Default
	case "list", "ls":
		return List
	case "restart", "reboot":
		return Restart
	case "shutdown":
		return Shutdown
	case "update", "upgrade":
		return Update
	case "fork":
		return Fork
	case "stats", "usage", "tokens":
		return Stats
	}
	return ""
}

// coreControlExtra: the control names of the rebuilt core that v0.1.20
// did not have. Bare, `helper x`, `/x` and `!x` reach them; `pi x`
// does not.
func coreControlExtra(name string) bool {
	switch name {
	case "list", "ls", "wake", "restart", "reboot", "shutdown", "update", "upgrade", "fork", "stats", "usage", "tokens":
		return true
	}
	return false
}

// workNatural: the work chat's names after any prefix (v0.1.20
// workNaturalCommandName :528, plus the core's own commands).
func workNatural(name string) Name {
	switch name {
	case "answer":
		return Answer
	case "", "help", "menu", "?":
		return Help
	case "status":
		return Status
	case "stats", "usage", "tokens":
		return Stats
	case "close":
		return Close
	case "park":
		return Park
	case "resume", "unpark":
		return Resume
	case "retry":
		return Retry
	case "cancel", "stop":
		return Cancel
	case "send-file", "send-image", "file", "image":
		return SendFile
	}
	return workSettings(name)
}

func workSettings(name string) Name {
	switch name {
	case "rename":
		return Rename
	case "details", "detail":
		return Details
	case "publish-history", "sync-history", "import-history":
		return PublishHistory
	case "skills", "skill":
		return Skills
	case "model", "models", "model-profile", "model-profiles", "profiles":
		return Model
	case "effort", "efforts", "reasoning-effort", "thinking-effort", "thinking":
		return Effort
	case "default", "defaults":
		return Default
	case "unpause":
		return Unpause
	case "fork":
		return Fork
	case "restart":
		return Restart
	case "shutdown":
		return Shutdown
	case "queue":
		return Queue
	case "goal":
		return Goal
	}
	return ""
}

// workShort: the short names `/`, `!` and `pi` accept in a work chat
// (v0.1.20 workLegacyCommandName :571).
func workShort(name string) Name {
	switch name {
	case "h":
		return Help
	case "st":
		return Status
	case "cl":
		return Close
	case "rt":
		return Retry
	case "x":
		return Cancel
	case "img", "f":
		return SendFile
	case "rn":
		return Rename
	case "d":
		return Details
	case "ph", "sync":
		return PublishHistory
	}
	return ""
}

// workBare: the names a work chat accepts without a prefix (v0.1.20
// workBareCommandName :221). `help` only with no argument or an advanced
// one; `beacon` was bare in v0.1.20 and is removed.
func workBare(name string) Name {
	switch name {
	case "help", "menu", "?", "h":
		return Help
	case "model", "models":
		return Model
	case "effort", "reasoning-effort", "thinking-effort", "thinking", "efforts":
		return Effort
	case "default", "defaults":
		return Default
	}
	return ""
}
