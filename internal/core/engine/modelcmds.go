package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// Model and reasoning-effort commands of both chats (gap batch B, F-TRN-7,
// F-TRN-8): v0.1.20's grammar and texts (model_profile_commands.go,
// reasoning_effort_commands.go, model_settings_summary.go) for the Pi
// models of the signed-in account. Third-party model profiles, providers,
// catalogs, key intake and `model doctor` were removed by the owner.
//
// The chat's model and effort live on its thread row; a turn reads them
// when it starts. Changes interrupt and continue helper-owned active work
// (v0.1.20 captured them when a turn was queued).

// Selection sources stored on the thread (v0.1.20's values, which migrated
// threads carry; "user" / "default" are the rebuilt core's earlier ones).
const (
	modelSrcGlobalDefault = "global_default"
	modelSrcChatOverride  = "chat_override"
	modelSrcLegacy        = "legacy"

	effortSrcExplicit        = "explicit"
	effortSrcModelDefault    = "model_default"
	effortSrcExecutorDefault = "executor_default"
	effortSrcHelperDefault   = "helper_default"
	effortSrcGlobalDefault   = "global_default"
)

// textModelRemoved answers the removed third-party model subcommands.
const textModelRemoved = "Third-party model setup was removed from this helper; it uses the Pi models of the signed-in account."

// modelChat is what a model or effort command knows about its chat.
type modelChat struct {
	cs                          *convState
	kind                        string // "Work" or "Control"
	control                     bool
	label                       string
	running                     bool
	switching                   bool
	currentModel, currentEffort string
	th                          store.Thread
	defs                        globalDefaults
	models                      []Model
}

// loadModelChat reads the chat's thread, the global defaults and the Pi
// models; "" text means ok, else it is the reply.
func (e *Engine) loadModelChat(ctx context.Context, cs *convState) (modelChat, string) {
	c := modelChat{cs: cs, kind: "Work"}
	e.mu.Lock()
	c.control, c.label, c.running = cs.kind == store.KindControl, cs.label, cs.running != nil
	e.mu.Unlock()
	if c.control {
		c.kind = "Control"
	}
	models, err := e.ag.Models(ctx)
	if err != nil {
		return c, catalogText("modelcmds.load-model-chat.codex-did-not-list-its-models", userError(err.Error()))
	}
	c.models = models
	info := e.turnInfo(cs.id)
	c.currentModel, c.currentEffort = info.Model, info.Effort
	err = e.update(func(tx *store.Tx) error {
		th, ok, err := tx.Thread(cs.id)
		if err != nil {
			return err
		}
		if !ok {
			// A chat without a thread row yet (the control chat before
			// its first question) gets the global defaults with it.
			if th, err = e.newChatThread(tx, cs.id, ""); err != nil {
				return err
			}
		}
		c.th = th
		if _, c.switching, err = tx.ModelSwitch(cs.id); err != nil {
			return err
		}
		c.defs, err = e.readGlobalDefaults(tx)
		return err
	})
	if err != nil {
		return c, catalogText("modelcmds.load-model-chat.could-not-read-this-chat-s", userError(err.Error()))
	}
	return c, ""
}

// selector is a stored model name: "" (or v0.1.20's "default") is the
// account default of Pi's model/list (TurnSettings).
func selector(model string) string {
	if strings.EqualFold(strings.TrimSpace(model), "default") {
		return ""
	}
	return strings.TrimSpace(model)
}

func (c modelChat) modelID() string { return selector(firstNonEmpty(c.th.PendingModel, c.th.Model)) }

// resolve finds a selector's model: the account default for "".
func resolveModel(models []Model, sel string) (Model, bool) {
	if sel == "" {
		return defaultModel(models)
	}
	return findModel(models, sel)
}

func (c modelChat) model() (Model, bool) { return resolveModel(c.models, c.modelID()) }

// TurnSettings is the model and effort a turn sends to Pi: the chat's
// selector resolved as `model status` shows it ("" is the account default
// of model/list), and its effort, else that model's default. v0.1.20 sent
// both with every turn; a turn that left them out ran with whatever
// Pi's own config or the thread chose, which the chat did not show.
// A selector Pi does not list is sent as it is.
func TurnSettings(models []Model, sel, effort string) (string, string) {
	m, ok := resolveModel(models, selector(sel))
	if !ok {
		return selector(sel), effort
	}
	return m.ID, firstNonEmpty(effort, m.Effort)
}

// officialLabel is v0.1.20's modelSnapshotExactLabel of a Pi model.
func officialLabel(models []Model, sel string) string {
	id := sel
	if m, ok := resolveModel(models, sel); ok {
		id = m.ID
	}
	if id == "" {
		return catalogText("modelcmds.official-label.codex-official-account-default-exact-slug")
	}
	return catalogText("modelcmds.official-label.codex-official", id)
}

// selectorLabel is v0.1.20's modelSnapshotSelectorLabel.
func selectorLabel(sel string) string {
	if sel == "" {
		return catalogText("modelcmds.selector-label.default-dynamic-codex-account-default")
	}
	return "official:" + sel
}

func modelSourceLabel(src string) string {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case modelSrcGlobalDefault, "default":
		return "global default"
	case modelSrcChatOverride, "user":
		return "chat override"
	case modelSrcLegacy, "":
		return "legacy session (selection source unavailable)"
	}
	return catalogText("modelcmds.model-source-label.selection-source-unavailable")
}

func effortSourceLabel(src string) string {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case effortSrcExplicit, "user":
		return "chat override"
	case effortSrcGlobalDefault:
		return "global default"
	case effortSrcModelDefault, "default":
		return catalogText("defaults.cmd-default-control.model-advertised-default")
	case effortSrcExecutorDefault:
		return "Pi runtime default"
	case effortSrcHelperDefault:
		return "helper fallback"
	}
	return "runtime fallback"
}

// effortSource normalizes the rebuilt core's earlier source names.
func effortSource(src string) string {
	switch src {
	case "user":
		return effortSrcExplicit
	case "default":
		return effortSrcModelDefault
	}
	return src
}

// effort is the effort the chat's next turn runs with, and its source.
func (c modelChat) effort() (string, string) {
	if v := firstNonEmpty(c.th.PendingEffort, c.th.Effort); v != "" {
		return v, effortSource(c.th.EffortSource)
	}
	if c.control {
		return ctlEffortFallback, effortSrcHelperDefault // v0.1.20 DefaultControlFallbackReasoningEffort
	}
	if m, ok := c.model(); ok && m.Effort != "" {
		return m.Effort, effortSrcExecutorDefault
	}
	return "runtime fallback", ""
}

// summary is v0.1.20's currentChatModelSummaryLines.
func (c modelChat) summary() []string {
	eff, src := c.effort()
	defaultLabel := officialLabel(c.models, selector(c.defs.Model))
	if sel := selector(c.defs.Model); strings.Contains(sel, "/") {
		defaultLabel = sel
	}
	return []string{
		catalogText("modelcmds.summary.current-chat-model", c.kind),
		catalogText("modelcmds.summary.session", c.label),
		catalogText("modelcmds.summary.effective", officialLabel(c.models, c.modelID())),
		catalogText("modelcmds.summary.selector", selectorLabel(c.modelID())),
		catalogText("modelcmds.summary.selection", modelSourceLabel(c.th.ModelSource)),
		catalogText("modelcmds.summary.effective-effort", eff, effortSourceLabel(src)),
		catalogText("modelcmds.summary.applies-to-this-chat-active-work"),
		catalogText("modelcmds.summary.global-default-for-new-chats-existing", defaultLabel),
	}
}

// modelStatusText is v0.1.20's formatChatModelStatus (no Pi thread id:
// the rebuilt core shows no internal ids).
func (c modelChat) modelStatusText() string {
	lines := []string{catalogText("modelcmds.model-status-text.chat", c.kind)}
	lines = append(lines, c.summary()[1:]...)
	lines = append(lines, catalogText("dashboard.session-details.model-profile", officialLabel(c.models, c.modelID())))
	if c.switching {
		lines = append(lines, catalogText("modelcmds.model-status-text.switch-pending-the-saved-target-is"))
	}
	if c.running {
		lines = append(lines, catalogText("modelcmds.model-status-text.current-execution-model-effort", firstNonEmpty(c.currentModel, "not yet reported"), firstNonEmpty(c.currentEffort, "not yet reported")))
	}
	if c.running {
		lines = append(lines, catalogText("modelcmds.model-status-text.switchable-yes-an-active-task-is"))
	} else {
		lines = append(lines, catalogText("modelcmds.model-status-text.switchable-yes-switching-preserves-the-existing"))
	}
	return strings.Join(lines, "\n")
}

// verifiedModels is v0.1.20's printTeamsVerifiedModels for the official
// models.
func verifiedModels(models []Model, defs globalDefaults) string {
	lines := []string{"Verified models"}
	def, ok := defaultModel(models)
	if !ok {
		return strings.Join(append(lines, catalogText("modelcmds.verified-models.official-default-unavailable-codex-listed-no")), "\n")
	}
	if g, ok := resolveModel(models, selector(defs.Model)); ok {
		lines = append(lines, catalogText("modelcmds.verified-models.global-default", displayName(g), g.ID))
	}
	lines = append(lines, catalogText("modelcmds.verified-models.codex-account-default", displayName(def), def.ID), "", "Official Pi models")
	for _, m := range models {
		suffix := ""
		if m.ID == def.ID {
			suffix = " [account default]"
		}
		if m.Effort != "" {
			suffix += catalogText("modelcmds.verified-models.effort", m.Effort)
		}
		lines = append(lines, fmt.Sprintf("  - %s (`%s`)%s", displayName(m), m.ID, suffix))
	}
	return strings.Join(lines, "\n")
}

func displayName(m Model) string { return firstNonEmpty(m.DisplayName, m.ID) }

func (c modelChat) modelListText() string {
	return strings.Join(append(c.summary(), "", verifiedModels(c.models, c.defs)), "\n")
}

func modelWorkUsage() string {
	return strings.Join([]string{
		"Work chat model commands:",
		"- `model status` - show this chat's pinned profile",
		"- `model use <model> [effort]` - switch this chat and continue an active task",
		"- `model switch <name>` - alias for `model use`",
		"- `model reset` - switch this chat to the global default",
		"- `model fork <name>` - create a new Work chat with another profile",
		"- `model list` - show this chat's effective model first, then verified profiles",
		"- `effort list|status|set|reset` - inspect or change this chat's effort",
	}, "\n")
}

func modelControlUsage() string {
	return strings.Join([]string{
		"Model commands:",
		"- `model list` - show this chat's effective model first, then verified models (global default is labeled separately)",
		"- `model status` - show this Control chat's effective model, selection source, effort, and any active/queued model",
		"- `model use <model> [effort]` - switch this Control chat and continue active work",
		"- `model switch <model>` - alias for `model use`",
		"- `model reset` - switch this Control chat to the global default",
		"- `default model set <model>` - set the global default",
		"- `new <directory> --model <model>` - create a chat pinned to a model",
		"- `effort list|status|set|reset` - inspect or change Control chat effort",
	}, "\n")
}

// modelNaturalLanguageListRequest is v0.1.20's: a read-only question for
// the model list.
func modelNaturalLanguageListRequest(arg string) bool {
	value := strings.ToLower(strings.TrimSpace(arg))
	if value == "" {
		return false
	}
	for _, exact := range []string{"list", "ls", "profiles", "status", "current", "providers", "provider", "setup", "doctor"} {
		if value == exact || strings.HasPrefix(value, exact+" ") {
			return false
		}
	}
	for _, signal := range []string{
		"列出", "列出来", "列表", "有哪些", "有什么模型", "哪些模型", "可用模型", "所有模型", "全部模型",
		"what model", "which model", "models are available", "available model", "list model", "show model", "all model",
	} {
		if strings.Contains(value, signal) {
			return true
		}
	}
	return false
}

// commandParts splits `<sub> <rest>`, sub lower-cased (v0.1.20
// modelCommandParts).
func commandParts(arg string) (string, string) {
	arg = strings.TrimSpace(arg)
	sub, rest, _ := strings.Cut(arg, " ")
	return strings.ToLower(strings.TrimSpace(sub)), strings.TrimSpace(rest)
}

type modelAction uint8

const (
	modelReply modelAction = iota
	modelStatus
	modelList
	modelUse
	modelReset
	modelFork
	modelEffort
)

func (e *Engine) cmdModelChat(ctx context.Context, j cmdJob, cs *convState, arg string) {
	e.mu.Lock()
	kind := cs.kind
	e.mu.Unlock()
	action, value := parseModelChatCommand(kind, arg)
	if action == modelReply {
		e.reply(j, value, nil)
		return
	}
	c, failed := e.loadModelChat(ctx, cs)
	if failed != "" {
		e.reply(j, failed, nil)
		return
	}
	switch action {
	case modelStatus:
		e.reply(j, c.modelStatusText(), nil)
	case modelList:
		e.reply(j, c.modelListText(), nil)
	case modelUse:
		e.modelSwitch(ctx, j, c, value, modelSrcChatOverride)
	case modelReset:
		e.modelSwitch(ctx, j, c, "", modelSrcGlobalDefault)
	case modelFork:
		e.modelFork(ctx, j, c, value)
	case modelEffort:
		e.effortCommand(ctx, j, c, value)
	}
}

// Resolve syntax-only replies before paying for Pi model discovery.
func parseModelChatCommand(kind, arg string) (modelAction, string) {
	if modelNaturalLanguageListRequest(arg) {
		return modelList, ""
	}
	sub, rest := commandParts(arg)
	usage := modelWorkUsage
	if kind == store.KindControl {
		usage = modelControlUsage
	}
	switch sub {
	case "", "status", "current":
		return modelStatus, ""
	case "list", "ls", "profiles":
		return modelList, ""
	case "switch", "use", "set":
		if sub == "set" && kind != store.KindControl {
			return modelReply, usage()
		}
		if rest == "" {
			return modelReply, catalogText("modelcmds.cmd-model-chat.usage-model-use-model-effort")
		}
		return modelUse, rest
	case "reset":
		return modelReset, ""
	case "fork", "new":
		return parseModelFork(kind, rest)
	case "effort", "reasoning-effort", "thinking-effort":
		return modelEffort, rest
	case "default", "set-default":
		if kind == store.KindControl {
			return modelReply, catalogText("modelcmds.cmd-model-chat.global-defaults-moved-to-the-control")
		}
	case "providers", "provider", "catalog", "catalogs", "subscription", "subscriptions", "setup", "guide", "add", "create",
		"key", "api-key", "apikey", "doctor", "check", "delete", "remove", "rm":
		return modelReply, catalogText("modelcmds.cmd-model-chat.unknown-model-command", sub, textModelRemoved, usage())
	}
	return modelReply, usage()
}

func parseModelFork(kind, ref string) (modelAction, string) {
	if kind == store.KindControl {
		return modelReply, modelControlUsage()
	}
	if ref == "" {
		return modelReply, catalogText("modelcmds.cmd-model-chat.usage-model-fork-profile")
	}
	return modelFork, ref
}

// targetModel resolves `model switch|fork <ref>`: "default" is the
// account default.
func (c modelChat) targetModel(ref string) (string, Model, string) {
	ref = strings.Trim(strings.TrimSpace(ref), "`")
	if sel := selector(ref); sel == "" {
		m, _ := defaultModel(c.models)
		return "", m, ""
	}
	m, ok := findModel(c.models, ref)
	if !ok {
		return "", Model{}, catalogText("modelcmds.target-model.unknown-model-send-model-list-to", ref)
	}
	return m.ID, m, ""
}

// effortForSwitch is v0.1.20's reasoningEffortForModelSwitch: an explicit
// effort the target supports stays; otherwise the target's advertised
// default.
func (c modelChat) effortForSwitch(target Model) (string, string, string) {
	cur := firstNonEmpty(c.th.PendingEffort, c.th.Effort)
	src := effortSource(c.th.EffortSource)
	explicit := src == effortSrcExplicit && cur != ""
	_, supported := findEffort(target, cur)
	if explicit && supported {
		return cur, src, ""
	}
	if target.Effort == "" {
		if cur != "" && supported {
			return cur, src, ""
		}
		return "", effortSrcModelDefault, catalogText("modelcmds.effort-for-switch.reasoning-effort-will-use-the-target")
	}
	notice := ""
	if explicit && !strings.EqualFold(cur, target.Effort) {
		notice = catalogText("modelcmds.effort-for-switch.your-explicit-reasoning-effort-is-not", cur, target.Effort)
	}
	return target.Effort, effortSrcModelDefault, notice
}

// modelSwitch is v0.1.20's switchChatModelProfileWithSource; ref "" is the
// global default (`model reset`).
func (e *Engine) modelSwitch(ctx context.Context, j cmdJob, c modelChat, ref, source string) {
	sel, target := "", Model{}
	explicitEffort := ""
	if source == modelSrcGlobalDefault {
		sel = selector(c.defs.Model)
		target, _ = resolveModel(c.models, sel)
	} else {
		var failed string
		sel, target, explicitEffort, failed = c.modelAndEffort(ref)
		if failed != "" {
			e.reply(j, failed, nil)
			return
		}
	}
	if sel == "" && target.ID != "" {
		sel = target.ID
	}
	eff, effSrc, notice := c.effortForSwitch(target)
	if source == modelSrcGlobalDefault && strings.Contains(target.ID, "/") {
		eff, effSrc = globalDefaultEffort(c.defs, target)
		if eff == "" {
			eff, effSrc = target.Effort, effortSrcModelDefault
		}
		notice = ""
	}
	if explicitEffort != "" {
		eff, effSrc = explicitEffort, effortSrcExplicit
	}
	text := catalogText("modelcmds.model-switch.model-profile-switched-for-this-chat", c.kind, officialLabel(c.models, sel), eff, modelSourceLabel(source))
	oldModel, oldEffort := TurnSettings(c.models, c.modelID(), c.th.Effort)
	newModel, newEffort := TurnSettings(c.models, sel, eff)
	if oldModel == newModel && oldEffort == newEffort && c.th.ModelSource == source {
		text = catalogText("modelcmds.model-switch.model-profile-already-selected-for-this", c.kind, officialLabel(c.models, sel), modelSourceLabel(source))
	}
	if notice != "" && explicitEffort == "" {
		text += "\n\n" + notice
	}
	e.applyModelEffort(ctx, j, c, sel, source, eff, effSrc, text)
}

// modelAndEffort first resolves the complete name, preserving display names
// containing spaces. Only then may the last token be an explicit effort.
func (c modelChat) modelAndEffort(ref string) (string, Model, string, string) {
	ref = strings.Trim(strings.TrimSpace(ref), "`")
	sel, m, failed := c.targetModel(ref)
	if failed == "" {
		return sel, m, "", ""
	}
	name, level, hasLevel := strings.Cut(ref, ":")
	if !hasLevel || name == "official" {
		fields := strings.Fields(ref)
		if len(fields) < 2 {
			return "", Model{}, "", failed
		}
		name, level = strings.Join(fields[:len(fields)-1], " "), fields[len(fields)-1]
	}
	sel, m, failed = c.targetModel(name)
	if failed != "" {
		return "", Model{}, "", failed
	}
	eff, ok := findEffort(m, strings.TrimSpace(level))
	if !ok {
		return "", Model{}, "", fmt.Sprintf("reasoning effort %q is not supported by model %q; available values: %s", level, m.ID, effortNames(m))
	}
	return sel, m, eff, ""
}

// changeThread applies fn to the conversation's thread row, creating it
// when missing.
func (e *Engine) changeThread(tx *store.Tx, cs *convState, fn func(*store.Thread)) error {
	th, ok, err := tx.Thread(cs.id)
	if err != nil {
		return err
	}
	if !ok {
		e.mu.Lock()
		threadID, cwd := cs.threadID, cs.cwd
		e.mu.Unlock()
		if th, err = e.newChatThread(tx, cs.id, cwd); err != nil {
			return err
		}
		th.ThreadID = threadID
	}
	fn(&th)
	return tx.Bind(th)
}

// effortCommand is v0.1.20's handleReasoningEffortCommand.
func (e *Engine) effortCommand(ctx context.Context, j cmdJob, c modelChat, arg string) {
	sub, rest := commandParts(arg)
	m, known := c.model()
	switch sub {
	case "", "status", "current":
		e.reply(j, c.effortStatusText(m, known), nil)
	case "list", "ls", "options", "choices":
		if !known || len(m.Efforts) == 0 {
			e.reply(j, catalogText("modelcmds.effort-command.model-did-not-advertise-any-reasoning", firstNonEmpty(m.ID, c.modelID())), nil)
			return
		}
		e.reply(j, c.effortListText(m), nil)
	case "set", "switch", "use":
		if rest == "" {
			e.reply(j, catalogText("modelcmds.effort-command.usage-effort-set-value"), nil)
			return
		}
		e.effortSet(ctx, j, c, m, known, rest, effortSrcExplicit)
	case "reset", "default":
		// The global default effort when it suits the model, else the
		// model's advertised default (v0.1.20).
		if eff, src := globalDefaultEffort(c.defs, m); eff != "" {
			e.effortSet(ctx, j, c, m, known, eff, src)
			return
		}
		if m.Effort == "" {
			e.reply(j, catalogText("modelcmds.effort-command.model-did-not-advertise-a-default", firstNonEmpty(m.ID, c.modelID())), nil)
			return
		}
		e.effortSet(ctx, j, c, m, known, m.Effort, effortSrcModelDefault)
	case "help", "?":
		e.reply(j, reasoningEffortUsage(), nil)
	default:
		if rest == "" {
			e.effortSet(ctx, j, c, m, known, sub, effortSrcExplicit)
			return
		}
		e.reply(j, reasoningEffortUsage(), nil)
	}
}

func reasoningEffortUsage() string {
	return strings.Join([]string{
		"Reasoning effort commands:",
		"- `effort status` - show this chat's current effort",
		"- `effort list` - list model-advertised choices",
		"- `effort set <value>` - switch this chat and continue an active task",
		"- `effort reset` - use the current model's advertised default",
	}, "\n")
}

func effortNames(m Model) string {
	names := make([]string, 0, len(m.Efforts))
	for _, e := range m.Efforts {
		names = append(names, "`"+e+"`")
	}
	return strings.Join(names, ", ")
}

// effortStatusText is v0.1.20's formatReasoningEffortStatus.
func (c modelChat) effortStatusText(m Model, known bool) string {
	eff, src := c.effort()
	lines := []string{
		catalogText("modelcmds.effort-status-text.current-chat-effort", c.kind),
		catalogText("modelcmds.effort-status-text.effective-for-next-turn", eff),
		catalogText("modelcmds.effort-status-text.source", effortSourceLabel(src)),
		catalogText("modelcmds.effort-status-text.applies-to-turns-that-start-after"),
	}
	if !known {
		return strings.Join(append(lines, catalogText("modelcmds.effort-status-text.dynamic-list-unavailable-codex-did-not")), "\n")
	}
	lines = append(lines, catalogText("modelcmds.effort-status-text.model-for-this-chat", m.ID))
	if m.Effort != "" {
		lines = append(lines, catalogText("modelcmds.effort-status-text.model-advertised-default", m.Effort))
	}
	if len(m.Efforts) > 0 {
		lines = append(lines, catalogText("modelcmds.effort-status-text.available", effortNames(m)))
	}
	return strings.Join(lines, "\n")
}

// effortListText is v0.1.20's formatReasoningEffortCatalog.
func (c modelChat) effortListText(m Model) string {
	lines := []string{catalogText("modelcmds.effort-list-text.current-chat-effort-choices-for", displayName(m))}
	cur, _ := c.effort()
	for _, opt := range m.Efforts {
		var marks []string
		if strings.EqualFold(opt, cur) {
			marks = append(marks, "current")
		}
		if strings.EqualFold(opt, m.Effort) {
			marks = append(marks, catalogText("defaults.cmd-default-control.model-advertised-default"))
		}
		line := "- `" + opt + "`"
		if len(marks) > 0 {
			line += " (" + strings.Join(marks, ", ") + ")"
		}
		lines = append(lines, line)
	}
	return strings.Join(append(lines, "", catalogText("modelcmds.effort-list-text.use-effort-set-value-to-switch")), "\n")
}

// effortSet is v0.1.20's setReasoningEffortFromCatalog.
func (e *Engine) effortSet(ctx context.Context, j cmdJob, c modelChat, m Model, known bool, requested, source string) {
	if !known || len(m.Efforts) == 0 {
		e.reply(j, catalogText("modelcmds.effort-set.could-not-list-reasoning-efforts-model", firstNonEmpty(m.ID, c.modelID())), nil)
		return
	}
	eff, ok := findEffort(m, requested)
	if !ok {
		e.reply(j, fmt.Sprintf("reasoning effort %q is not supported by model %q; available values: %s", strings.TrimSpace(requested), m.ID, effortNames(m)), nil)
		return
	}
	prev := firstNonEmpty(c.th.PendingEffort, c.th.Effort, "unset")
	text := catalogText("modelcmds.effort-set.reasoning-effort-updated-for-this-chat",
		c.kind, prev, eff, m.ID, effortSourceLabel(source))
	e.applyModelEffort(ctx, j, c, c.modelID(), c.th.ModelSource, eff, source, text)
}

// globalDefaultEffort is v0.1.20's ResolveDefaultReasoningEffort for a
// model: the global default effort when the model supports it, else (when
// one is set, or the global model is explicit) the model's default.
func globalDefaultEffort(d globalDefaults, m Model) (string, string) {
	if d.Effort == "" {
		if d.Model != "" && m.Effort != "" {
			return m.Effort, effortSrcModelDefault
		}
		return "", ""
	}
	if eff, ok := findEffort(m, d.Effort); ok {
		return eff, effortSrcGlobalDefault
	}
	if m.Effort != "" {
		return m.Effort, effortSrcModelDefault
	}
	return "", ""
}

// modelFork is v0.1.20's forkWorkChatWithModelProfile: a new Work chat in
// the same directory, on a new Pi thread, pinned to the model, with the
// global default effort. The source chat hears about it once the chat
// exists (announceModelFork); a restart in between loses nothing (the
// conversation and the announcement are in the store).
func (e *Engine) modelFork(ctx context.Context, j cmdJob, c modelChat, ref string) {
	sel, target, failed := c.targetModel(ref)
	if failed != "" {
		e.reply(j, failed, nil)
		return
	}
	eff, effSrc := globalDefaultEffort(c.defs, target)
	e.mu.Lock()
	cwd, title, srcLabel := c.cs.cwd, c.cs.title, c.cs.label
	e.mu.Unlock()
	machine := e.machineLabel() // reads the store: not inside the transaction
	if cwd == "" {
		cwd = c.th.Cwd
	}
	name := firstNonEmpty(sel, "default")
	var id int64
	e.complete(j, func(tx *store.Tx) error {
		label, err := e.nextLabel(tx)
		if err != nil {
			return err
		}
		// v0.1.20 forkWorkChatWithModelProfile: the source chat's title.
		id, err = tx.CreateConversation(store.NewConversation{Label: label, Kind: store.KindWork, Channel: e.cfg.ChannelName,
			Title: workTitle(machine, "", titleBody(title, srcLabel, machine, e.cfg.Machine), cwd), TitleSource: "auto"})
		if err != nil {
			return err
		}
		if err := tx.Bind(store.Thread{ConvID: id, Cwd: cwd, Model: sel, ModelSource: modelSrcChatOverride,
			Effort: eff, EffortSource: effSrc}); err != nil {
			return err
		}
		if err := tx.SetModelForkNote(id, modelForkNote{Src: c.cs.id, Model: name}); err != nil {
			return err
		}
		if err := tx.SetMeta(forkChildKey(id), "1"); err != nil {
			return err
		}
		_, err = e.refresh(tx, id)
		return err
	})
	if id != 0 {
		e.mu.Lock()
		if n := e.convs[id]; n != nil {
			n.cwd = cwd
		}
		e.mu.Unlock()
		e.createChatNow(ctx, id)
	}
}

// modelForkNote records, until its chat exists, which chat asked for a
// `model fork` and with which model.
type modelForkNote = store.ModelForkNote

func modelForkOf(tx *store.Tx, conv int64) (modelForkNote, error) {
	n, _, err := tx.ModelForkNote(conv)
	return n, err
}

// announceModelFork posts v0.1.20's notices of a `model fork` chat: its
// created notice and ready anchor (naming the model), and the link in the
// chat that asked for it.
func (e *Engine) announceModelFork(tx *store.Tx, id int64, label, cwd, url string, n modelForkNote) error {
	if err := e.enqueueNotice(tx, id, "ready:"+label, textWorkChatCreated(label, cwd)); err != nil {
		return err
	}
	anchor := strings.Replace(textWorkChatReady(label, cwd), "\nCommands: ", "\nExecution target: model:"+n.Model+"\nCommands: ", 1)
	if err := e.enqueueNotice(tx, id, "anchor:"+label, anchor); err != nil {
		return err
	}
	if err := e.enqueueNotice(tx, n.Src, fmt.Sprintf("modelfork:%d", id),
		catalogText("modelcmds.announce-model-fork.forked-work-chat-with-model-profile", label, n.Model, url)); err != nil {
		return err
	}
	return tx.DeleteModelForkNote(id)
}

// cmdEffortChat is `effort …` in either chat.
func (e *Engine) cmdEffortChat(ctx context.Context, j cmdJob, cs *convState, arg string) {
	c, failed := e.loadModelChat(ctx, cs)
	if failed != "" {
		e.reply(j, failed, nil)
		return
	}
	e.effortCommand(ctx, j, c, arg)
}
