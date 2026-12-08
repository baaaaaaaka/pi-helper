import fs from "node:fs";
import { dirname, join, resolve } from "node:path";
import type { AgentSessionRuntime, CreateAgentSessionRuntimeFactory, ExtensionFactory, ScopedModel, SessionManager, SettingsManager } from "@earendil-works/pi-coding-agent";
import { Submissions } from "../../pih-control/src/submission.ts";
import { installWriteBarrier } from "../../pih-control/src/write-barrier.ts";
import type { LeaseOptions } from "../../pih-control/src/session-lease.ts";
import type { HostEvent, Request, SessionTarget } from "./protocol.ts";
import { latestForkPoint } from "./fork-point.ts";
import { controlInteractiveMode, initialTuiMode } from "./pi-tui.ts";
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
    extensionFactories?: ExtensionFactory[];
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
    report: HostOptions["report"]): ExtensionFactory {
    return (pi) => {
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
            if (target) report({ type: "session_event", target, event: { type: event.type, kind: event.kind } });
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

function makeRuntime(pi: Pi, options: HostOptions, barrier: Barrier, submissions: Submissions,
    terminal: VirtualTerminal): CreateAgentSessionRuntimeFactory {
    const extensionFactories = [...(options.extensionFactories ?? []),
        controls(barrier, submissions, terminal, options.report)];
    return async ({ cwd, agentDir, sessionManager, sessionStartEvent }) => {
        const path = barrier.pin(sessionManager.getSessionFile()!);
        const target = { path, id: sessionManager.getSessionId() };
        const manager = submissions.wrapManager(sessionManager, target);
        const projectTrusted = new pi.ProjectTrustStore(agentDir).get(cwd) ?? true;
        const settingsManager = fullscreen(pi.SettingsManager.create(cwd, agentDir, { projectTrusted }));
        const services = await pi.createAgentSessionServices({
            cwd, agentDir, settingsManager,
            resourceLoaderOptions: { extensionFactories, packageCommandOutput: "capture" },
        });
        const modelPatterns = settingsManager.getEnabledModels();
        const scope = modelPatterns?.length
            ? await pi.resolveModelScopeWithDiagnostics(modelPatterns, services.modelRuntime)
            : { scopedModels: [], diagnostics: [] };
        const created = await pi.createAgentSessionFromServices({
            services, sessionManager: manager, sessionStartEvent, scopedModels: scope.scopedModels,
            ...initialSelection(manager, settingsManager, scope.scopedModels),
        });
        const extensionErrors = services.resourceLoader.getExtensions().errors
            .slice(0, MAX_DIAGNOSTICS).map(({ path, error }) => ({ type: "error" as const, message: path + ": " + error }));
        const diagnostics = [...services.diagnostics, ...scope.diagnostics, ...extensionErrors].slice(0, MAX_DIAGNOSTICS);
        return { ...created, session: submissions.use(created.session, target), services, diagnostics };
    };
}

const REPLACEMENTS = ["switchSession", "newSession", "fork", "importFromJsonl"] as const;

function guardedRuntime(runtime: AgentSessionRuntime, barrier: Barrier, report: HostOptions["report"],
    submissions: Submissions) {
    let state: "ready" | "replacing" = "ready";
    const operations = new Map<PropertyKey, (...args: any[]) => unknown>();
    for (const name of REPLACEMENTS) {
        const replace = Reflect.get(runtime, name).bind(runtime);
        operations.set(name, async (...args) => {
            if (state === "replacing") return { cancelled: true };
            state = "replacing";
            const previous = submissions.target;
            try {
                return await submissions.replaceRuntime(() => barrier.replacing(() => replace(...args)));
            } finally {
                state = "ready";
                const target = submissions.target;
                barrier.retain(target?.path);
                if (target && target !== previous) report({ type: "ready", target });
            }
        });
    }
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
    const terminal = new VirtualTerminal();
    const submissions = new Submissions(options.nonce, options.now, options.report);
    try {
        const pi: Pi = await import(options.piEntry);
        const manager = openInitial(pi, barrier, options);
        const runtime = await pi.createAgentSessionRuntime(makeRuntime(pi, options, barrier, submissions, terminal), {
            cwd: manager.getCwd(), agentDir: options.agentDir, sessionManager: manager,
        });
        return await startInteractive(pi, guardedRuntime(runtime, barrier, options.report, submissions),
            barrier, submissions, terminal, options.report);
    } catch (error) {
        barrier.close();
        throw error;
    }
}

async function startInteractive(pi: Pi, runtime: AgentSessionRuntime, barrier: Barrier, submissions: Submissions,
    terminal: VirtualTerminal, report: HostOptions["report"]) {
    pi.initTheme(runtime.services.settingsManager.getTheme(), false);
    const mode = new pi.InteractiveMode(runtime, { terminal, tuiMode: initialTuiMode(pi.InteractiveMode.prototype),
        startupDiagnostics: runtime.takeUnreportedDiagnostics() });
    try {
        const redraw = controlInteractiveMode(mode, () => terminal.detach("detach"), report);
        await mode.init();
        void mode.run().catch((error) => report({ type: "fault", message: String(error) }));
        return new HostedSession(runtime, mode, barrier, submissions, terminal, redraw);
    } catch (error) {
        mode.stop("clear");
        await runtime.dispose();
        throw error;
    }
}

type Command = Exclude<Request, { type: "hello" }>;

class HostedSession {
    private closePromise?: Promise<void>;
    private readonly runtime: AgentSessionRuntime;
    private readonly mode: InstanceType<Pi["InteractiveMode"]>;
    private readonly barrier: Barrier;
    private readonly submissions: Submissions;
    readonly terminal: VirtualTerminal;
    private readonly redraw?: () => void;

    constructor(runtime: AgentSessionRuntime, mode: InstanceType<Pi["InteractiveMode"]>, barrier: Barrier,
        submissions: Submissions, terminal: VirtualTerminal, redraw?: () => void) {
        this.runtime = runtime;
        this.mode = mode;
        this.barrier = barrier;
        this.submissions = submissions;
        this.terminal = terminal;
        this.redraw = redraw;
    }

    get target() { return this.submissions.target!; }
    get busy() { return this.submissions.busy; }

    async command(request: Command, client: TerminalClient): Promise<unknown> {
        if (this.closePromise) throw new Error("Host is closing");
        switch (request.type) {
            case "deliver": return { status: this.submissions.deliver(request) };
            case "cancel": return this.submissions.cancel(request.target, request.selector);
            case "set_model": return this.setModel(request);
            case "set_thinking": return this.setThinking(request);
            case "fork_point":
                this.checkTarget(request.target);
                return { entryId: latestForkPoint(this.runtime.session.sessionManager), target: this.target };
            case "attach":
                this.terminal.attach(client, request.columns, request.rows);
                if (this.redraw) this.redraw();
                else if (this.terminal.isAttached(client)) this.terminal.resize(client, request.columns, request.rows);
                return {};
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
        const session = this.runtime.session;
        const model = this.runtime.services.modelRuntime.getModel(q.provider, q.model);
        if (!model) throw new Error("Unknown model: " + q.provider + "/" + q.model);
        await session.setModel(model);
        this.checkTarget(q.target);
        return { provider: session.model?.provider, model: session.model?.id, thinking: session.thinkingLevel };
    }

    private setThinking(q: Extract<Command, { type: "set_thinking" }>) {
        this.checkTarget(q.target);
        const session = this.runtime.session;
        if (!session.getAvailableThinkingLevels().includes(q.level)) throw new Error("Unsupported thinking level");
        session.setThinkingLevel(q.level);
        return { thinking: session.thinkingLevel };
    }

    close() {
        this.closePromise ??= this.dispose();
        return this.closePromise;
    }

    private async dispose() {
        this.submissions.close();
        this.terminal.detach("detach");
        try {
            this.mode.stop("clear");
        } finally {
            try {
                await this.runtime.dispose();
            } finally {
                this.barrier.close();
            }
        }
    }
}
