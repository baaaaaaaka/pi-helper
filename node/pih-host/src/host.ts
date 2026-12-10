import fs from "node:fs";
import { dirname, join, resolve } from "node:path";
import { subagentBackground } from "./background.ts";
import { routeClipboard } from "./clipboard.ts";
import type { AgentSession, AgentSessionRuntime, CreateAgentSessionRuntimeFactory, ExtensionFactory, ScopedModel, SessionManager, SettingsManager } from "@earendil-works/pi-coding-agent";
import { Submissions } from "../../pih-control/src/submission.ts";
import { protectRename } from "../../pih-control/src/session-selector.ts";
import { installWriteBarrier } from "../../pih-control/src/write-barrier.ts";
import type { LeaseOptions } from "../../pih-control/src/session-lease.ts";
import type { HostEvent, IdleStatus, Request, SessionTarget, TerminalEnvironment } from "./protocol.ts";
import { HostActivity, sessionActivity } from "./activity.ts";
import { restoreCheckpoint, saveCheckpoint } from "./checkpoint.ts";
import { latestForkPoint } from "./fork-point.ts";
import { controlInteractiveMode, initialTuiMode, interactiveInput, restoreDraft, terminalRefresh } from "./pi-tui.ts";
import { fileStamp, ManagedModelCatalog } from "./model-catalog.ts";
import { generateTitle } from "./title.ts";
import { VirtualTerminal } from "./virtual-terminal.ts";
import type { TerminalClient } from "./virtual-terminal.ts";

type Pi = typeof import("@earendil-works/pi-coding-agent");
type Barrier = ReturnType<typeof installWriteBarrier>;
export interface HostOptions extends LeaseOptions {
    piEntry: string;
    agentDir: string;
    cwd: string;
    sessionRoot: string;
    sessionFile?: string;
    leafId?: string;
    sessionId?: string;
    stateDir?: string;
    restore?: boolean;
    extensionFactories?: ExtensionFactory[];
    managedProviders?: readonly string[];
    onQuit?(): void;
    onInteractive?(host: HostedSession): Promise<void> | void;
    report(event: HostEvent): void;
}

const MAX_DIAGNOSTICS = 128;

function fullscreen(settings: SettingsManager) {
    const get = () => "fullscreen" as const;
    const set = () => {};
    return new Proxy(settings, {
        get: (target, name, receiver) => {
            if (name === "getTuiMode") return get;
            if (name === "setTuiMode") return set;
            return Reflect.get(target, name, receiver);
        },
    });
}

function controls(barrier: Barrier, submissions: Submissions, terminal: VirtualTerminal,
    report: HostOptions["report"], newId: () => string): ExtensionFactory {
    return (pi) => {
        const unwatch = submissions.watchBackground(subagentBackground(pi.events, newId));
        pi.on("session_shutdown", () => unwatch());
        pi.on("session_before_switch", (event) => {
            if (!event.targetSessionFile) return;
            try {
                barrier.pin(event.targetSessionFile);
            } catch (error) {
                report({ type: "fault", message: String(error) });
                return { cancel: true };
            }
        });
        pi.on("ui_prompt_start", (event) => {
            const target = submissions.target;
            if (target) {
                pi.appendEntry("pih.dialog");
                report({ type: "session_event", target, event: { type: event.type, kind: event.kind } });
            }
        });
        pi.on("ui_prompt_end", (event) => {
            const target = submissions.target;
            if (target) report({ type: "session_event", target, event: { type: event.type, kind: event.kind } });
        });
        pi.registerShortcut("ctrl+alt+q", {
            description: "Detach terminal",
            handler: async () => terminal.detach("detach"),
        });
    };
}

function initialSelection(manager: SessionManager, settings: SettingsManager, scoped: ScopedModel[]) {
    if (!scoped.length || manager.buildSessionContext().messages.length) return {};
    const provider = settings.getDefaultProvider();
    const id = settings.getDefaultModel();
    const selected = scoped.find((item) => item.model.provider === provider && item.model.id === id) ?? scoped[0];
    return { model: selected.model, thinkingLevel: selected.thinkingLevel };
}

function refreshPromptFiles(session: AgentSession, cwd: string, agentDir: string) {
    const names = ["SYSTEM.md", "APPEND_SYSTEM.md"];
    const files = [join(cwd, ".pi"), agentDir].flatMap((dir) => names.map((name) => join(dir, name)));
    const fingerprint = () => files.map(fileStamp).join("|");
    let loaded = fingerprint();
    return async () => {
        const next = fingerprint();
        if (next === loaded) return;
        await session.reload();
        loaded = next;
    };
}

function makeRuntime(pi: Pi, options: HostOptions, barrier: Barrier, submissions: Submissions,
    terminal: VirtualTerminal, activity: HostActivity, models: ManagedModelCatalog): CreateAgentSessionRuntimeFactory {
    const extensionFactories = [...(options.extensionFactories ?? []),
        controls(barrier, submissions, terminal, options.report, options.nonce)];
    return async ({ cwd, agentDir, sessionManager, sessionStartEvent }) => {
        const path = barrier.pin(sessionManager.getSessionFile()!);
        const target = { path, id: sessionManager.getSessionId() };
        const manager = submissions.wrapManager(sessionManager, target);
        const projectTrusted = new pi.ProjectTrustStore(agentDir).get(cwd) ?? true;
        const settingsManager = fullscreen(pi.SettingsManager.create(cwd, agentDir, { projectTrusted }));
        const before = models.stamp();
        // Services refresh the registry after the extensions register their providers.
        const modelRuntime = await pi.ModelRuntime.create({
            authPath: join(agentDir, "auth.json"), modelsPath: models.path, refreshOnCreate: false,
        });
        const services = await pi.createAgentSessionServices({
            cwd, agentDir, settingsManager, modelRuntime,
            resourceLoaderOptions: { extensionFactories, packageCommandOutput: "capture" },
        });
        models.remember(modelRuntime, before);
        const modelPatterns = settingsManager.getEnabledModels();
        const scope = modelPatterns?.length
            ? await pi.resolveModelScopeWithDiagnostics(modelPatterns, services.modelRuntime)
            : { scopedModels: [], diagnostics: [] };
        const created = await pi.createAgentSessionFromServices({
            services, sessionManager: manager, sessionStartEvent, scopedModels: scope.scopedModels,
            ...initialSelection(manager, settingsManager, scope.scopedModels),
        });
        created.session.subscribe((event) => {
            if (event.type !== "message_update" && event.type !== "bash_execution_update") activity.touch();
        });
        if (models.enabled) models.refreshBeforePrompt(created.session);
        const bash = created.session.executeBash.bind(created.session);
        created.session.executeBash = (...args) => activity.track(() => bash(...args));
        const extensionErrors = services.resourceLoader.getExtensions().errors
            .slice(0, MAX_DIAGNOSTICS).map(({ path, error }) => ({ type: "error" as const, message: path + ": " + error }));
        const diagnostics = [...services.diagnostics, ...scope.diagnostics, ...extensionErrors].slice(0, MAX_DIAGNOSTICS);
        return { ...created, session: submissions.use(created.session, target, refreshPromptFiles(created.session, cwd, agentDir)),
            services, diagnostics };
    };
}

const REPLACEMENTS = ["switchSession", "newSession", "fork", "importFromJsonl"] as const;

function guardedRuntime(runtime: AgentSessionRuntime, barrier: Barrier, report: HostOptions["report"],
    submissions: Submissions, activity: HostActivity, restoreRename: () => void) {
    let state: "ready" | "replacing" = "ready";
    const operations = new Map<PropertyKey, (...args: any[]) => unknown>();
    for (const name of REPLACEMENTS) {
        const replace = Reflect.get(runtime, name).bind(runtime);
        operations.set(name, async (...args) => {
            if (state === "replacing") return { cancelled: true };
            state = "replacing";
            const previous = submissions.target;
            try {
                return await activity.track(() =>
                    submissions.replaceRuntime(() => barrier.replacing(() => replace(...args))));
            } finally {
                state = "ready";
                const target = submissions.target;
                barrier.retain(target?.path);
                if (target && target !== previous) report({ type: "ready", target });
            }
        });
    }
    let disposed: Promise<void> | undefined;
    operations.set("dispose", () => disposed ??= (async () => {
        submissions.close();
        try {
            await runtime.dispose();
        } finally {
            restoreRename();
            barrier.close();
        }
    })());
    return new Proxy(runtime, {
        get: (target, key, receiver) => operations.get(key) ?? Reflect.get(target, key, receiver),
    });
}

function openInitial(pi: Pi, barrier: Barrier, options: HostOptions) {
    if (options.sessionFile) {
        const path = barrier.pin(options.sessionFile);
        const exists = fs.statSync(path, { throwIfNoEntry: false }) !== undefined;
        const session = pi.SessionManager.open(path, dirname(path), exists ? undefined : options.cwd);
        if (options.leafId) session.branch(options.leafId);
        return session;
    }
    const dir = resolve(options.sessionRoot) === join(options.agentDir, "sessions") ? undefined : options.sessionRoot;
    return pi.SessionManager.create(options.cwd, dir, { id: options.sessionId });
}

export async function createHost(options: HostOptions) {
    const barrier = installWriteBarrier(options.sessionRoot, options);
    const activity = new HostActivity(options.now);
    const terminal = new VirtualTerminal(activity.touch);
    routeClipboard(terminal);
    const report: HostOptions["report"] = (event) => {
        if (event.type !== "fault") activity.touch();
        options.report(event);
    };
    const submissions = new Submissions(options.nonce, options.now, report);
    const models = new ManagedModelCatalog(join(options.agentDir, "models.json"), options.managedProviders ?? []);
    try {
        const pi: Pi = await import(options.piEntry);
        const manager = openInitial(pi, barrier, options);
        if (options.restore && (!options.stateDir || !options.sessionFile)) throw new Error("Restore requires state and session paths");
        const checkpoint = options.restore ? restoreCheckpoint(options.stateDir!, manager) : undefined;
        const runtime = await pi.createAgentSessionRuntime(makeRuntime(pi, { ...options, report }, barrier,
            submissions, terminal, activity, models), {
            cwd: manager.getCwd(), agentDir: options.agentDir, sessionManager: manager,
        });
        const restoreRename = pi.SessionSelectorComponent ? protectRename(pi.SessionSelectorComponent.prototype) : () => {};
        const guarded = guardedRuntime(runtime, barrier, report, submissions, activity, restoreRename);
        return await startInteractive(pi, guarded, submissions, terminal, activity, options, checkpoint, models);
    } catch (error) {
        barrier.close();
        throw error;
    }
}

async function startInteractive(pi: Pi, runtime: AgentSessionRuntime, submissions: Submissions,
    terminal: VirtualTerminal, activity: HostActivity, options: HostOptions, checkpoint: ReturnType<typeof restoreCheckpoint>,
    models: ManagedModelCatalog) {
    pi.initTheme(runtime.services.settingsManager.getTheme(), false);
    const mode = new pi.InteractiveMode(runtime, { terminal, tuiMode: initialTuiMode(pi.InteractiveMode.prototype),
        startupDiagnostics: runtime.takeUnreportedDiagnostics() });
    try {
        const redraw = controlInteractiveMode(mode, () => {
            options.onQuit?.();
            terminal.detach("detach");
        }, options.report, () => terminal.detach("suspend"));
        if (checkpoint) restoreDraft(mode, checkpoint.draft);
        const refreshTerminal = await terminalRefresh(mode, terminal, options.piEntry);
        const parts: HostParts = {
            runtime, mode, submissions, terminal, activity, options, redraw, checkpoint, refreshTerminal, models,
        };
        const host = new HostedSession(parts);
        await activity.track(async () => {
            await submissions.replaceRuntime(async () => {
                await options.onInteractive?.(host);
                await mode.init();
                parts.input = interactiveInput(mode, activity.track, options.report);
            });
        });
        void mode.run().catch((error) => options.report({ type: "fault", message: String(error) }));
        return host;
    } catch (error) {
        try {
            mode.stop("clear");
        } finally {
            await runtime.dispose();
        }
        throw error;
    }
}

type Command = Exclude<Request, { type: "hello" }>;

type HostParts = {
    runtime: AgentSessionRuntime;
    mode: InstanceType<Pi["InteractiveMode"]>;
    submissions: Submissions;
    terminal: VirtualTerminal;
    activity: HostActivity;
    options: HostOptions;
    input?: ReturnType<typeof interactiveInput>;
    redraw?: () => void;
    refreshTerminal?: (environment: TerminalEnvironment) => void;
    checkpoint: ReturnType<typeof restoreCheckpoint>;
    models: ManagedModelCatalog;
};

class HostedSession {
    private closePromise?: Promise<void>;
    private pendingTerminal?: TerminalEnvironment;
    private terminalRefreshScheduled = false;
    private observation?: { token: string; revision: number; leaf: string | null; draft: string };
    private readonly parts: HostParts;

    constructor(parts: HostParts) {
        this.parts = parts;
        parts.activity.onChange = () => this.scheduleTerminalRefresh();
    }

    private scheduleTerminalRefresh() {
        if (!this.pendingTerminal || this.terminalRefreshScheduled || this.closePromise) return;
        this.terminalRefreshScheduled = true;
        setImmediate(() => {
            this.terminalRefreshScheduled = false;
            try {
                this.refreshTerminal();
            } catch (error) {
                this.parts.options.report({ type: "fault", message: String(error) });
            }
        });
    }

    private refreshTerminal() {
        const { activity, runtime, input, refreshTerminal } = this.parts;
        if (!this.pendingTerminal || !refreshTerminal || this.closePromise || !this.terminal.attached || !input || activity.pending ||
            this.busy || input.pending() || input.question()) return false;
        const state = sessionActivity(runtime.session);
        if (state.running || state.pendingInput || state.nextTurn || state.question || state.shell) return false;
        const environment = this.pendingTerminal;
        this.pendingTerminal = undefined;
        refreshTerminal(environment);
        return true;
    }

    private attach(request: Extract<Command, { type: "attach" }>, client: TerminalClient) {
        if (request.target) this.checkTarget(request.target);
        this.terminal.attach(client, request.columns, request.rows);
        if (!this.terminal.isAttached(client)) return {};
        this.pendingTerminal = this.parts.refreshTerminal ? request.environment : undefined;
        if (!this.refreshTerminal()) {
            if (this.parts.redraw) this.parts.redraw();
            else this.terminal.resize(client, request.columns, request.rows);
        }
        return {};
    }

    get terminal() { return this.parts.terminal; }
    get target() { return this.parts.submissions.target!; }
    get busy() { return this.parts.submissions.busy; }

    consumeCheckpoint() {
        this.parts.checkpoint?.consume();
        this.parts.checkpoint = undefined;
    }

    private idleCheck(purpose: "reclaim" | "upgrade" = "reclaim"): IdleStatus {
        const { runtime, input, activity, options } = this.parts;
        const { nextTurn, ...state } = sessionActivity(runtime.session);
        if (purpose === "reclaim") state.pendingInput ||= nextTurn;
        state.pendingInput ||= Boolean(input?.pending()) || (this.busy && !state.running && !state.shell);
        state.running ||= activity.pending;
        state.question ||= Boolean(input?.question());
        const attached = this.terminal.attached;
        const idle = !(attached || state.running || state.pendingInput || nextTurn || state.question || state.shell);
        if (!idle) {
            this.observation = undefined;
            return { ...state, attached, idle, lastUsed: activity.lastUsed };
        }
        const leaf = runtime.session.sessionManager.getLeafId();
        const draft = input?.draft() ?? "";
        const prior = this.observation;
        if (prior && (prior.leaf !== leaf || prior.draft !== draft)) activity.touch();
        if (prior?.revision !== activity.revision) {
            this.observation = { token: options.nonce(), revision: activity.revision, leaf, draft };
        }
        return { ...state, attached, idle, lastUsed: activity.lastUsed, token: this.observation!.token };
    }

    private saveAndStop(token: string) {
        if (this.idleCheck().token !== token) return { status: "in_use" };
        const { options, runtime } = this.parts;
        if (!options.stateDir) throw new Error("Host state directory is required");
        saveCheckpoint(options.stateDir, this.target.path, runtime.session.sessionManager,
            this.observation!.draft, options.nonce());
        this.close();
        return { status: "stopping" };
    }

    async command(request: Command, client: TerminalClient, signal?: AbortSignal): Promise<unknown> {
        if (this.closePromise) throw new Error("Host is closing");
        const { runtime, submissions, activity } = this.parts;
        if (request.type === "idle_check") {
            const purpose = submissions.paused ? "upgrade" : "reclaim";
            return { ...this.idleCheck(purpose), target: this.target, runSource: submissions.runSource };
        }
        if (request.type === "save_and_stop") return this.saveAndStop(request.token);
        if (request.type === "pause_input" || request.type === "resume_input") {
            if (!signal) throw new Error("Input pause requires a host connection");
            if (request.type === "pause_input") submissions.pauseInput(signal);
            else submissions.resumeInput(signal);
            return {};
        }
        if (request.type !== "fork_point") activity.touch();
        switch (request.type) {
            case "deliver": return { status: submissions.deliver(request) };
            case "cancel": return activity.track(() => submissions.cancel(request.target, request.selector));
            case "set_model": return activity.track(() => this.setModel(request));
            case "set_thinking": return this.setThinking(request);
            case "fork_point":
                this.checkTarget(request.target);
                return { entryId: latestForkPoint(runtime.session.sessionManager, request.runId), target: this.target };
            case "generate_title":
                this.checkTarget(request.target);
                return activity.track(() => generateTitle(runtime, request.text, this.parts.options.now(), signal));
            case "name_if_empty":
                this.checkTarget(request.target);
                if (!runtime.session.sessionName) runtime.session.setSessionName(request.text);
                return { name: runtime.session.sessionName };
            case "attach": return this.attach(request, client);
            case "detach":
                if (this.terminal.isAttached(client)) this.terminal.detach("detach");
                return {};
            case "terminal_input": this.terminal.receive(client, request.data); return {};
            case "terminal_reply": this.terminal.reply(client, request.queryId, request.data); return {};
            case "resize": this.terminal.resize(client, request.columns, request.rows); return {};
        }
    }

    private checkTarget(request: SessionTarget) {
        if (this.target.id !== request.id || this.target.path !== request.path) throw new Error("Session target changed");
    }

    private async setModel(q: Extract<Command, { type: "set_model" }>) {
        this.checkTarget(q.target);
        const { runtime } = this.parts;
        const session = runtime.session;
        await this.parts.models.refresh(runtime.services.modelRuntime, q.provider);
        this.checkTarget(q.target);
        const model = runtime.services.modelRuntime.getModel(q.provider, q.model);
        if (!model) throw new Error("Unknown model: " + q.provider + "/" + q.model);
        await session.setModel(model);
        this.checkTarget(q.target);
        return { provider: session.model?.provider, model: session.model?.id, thinking: session.thinkingLevel };
    }

    private setThinking(q: Extract<Command, { type: "set_thinking" }>) {
        this.checkTarget(q.target);
        const session = this.parts.runtime.session;
        if (!session.getAvailableThinkingLevels().includes(q.level)) throw new Error("Unsupported thinking level");
        session.setThinkingLevel(q.level);
        return { thinking: session.thinkingLevel };
    }

    close() {
        this.closePromise ??= this.dispose();
        return this.closePromise;
    }

    private async dispose() {
        const { runtime, mode } = this.parts;
        this.terminal.detach("detach");
        try {
            mode.stop("clear");
        } finally {
            await runtime.dispose();
        }
    }
}
