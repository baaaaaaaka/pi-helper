import { AsyncLocalStorage } from "node:async_hooks";
import { setImmediate } from "node:timers";
import { selectCancel } from "./cancel.ts";
import { continueQueue } from "./pi-input.ts";
import type { AgentSession, PromptOptions, SessionManager } from "@earendil-works/pi-coding-agent";
import type { Delivery, HostEvent, SessionTarget } from "../../pih-host/src/protocol.ts";
import type { Background } from "../../pih-host/src/background.ts";

type Message = Parameters<SessionManager["appendMessage"]>[0];
type Disposition = "started" | "queued" | "handled";
type Submit = { inputId: string; source: "teams" | "tui" | "unknown"; text: string; cancelled?: true;
    restoreNextTurn?: () => void };
type NextTurn = { _pendingNextTurnMessages?: unknown[] };
// waiting: Pi is idle but an extension still runs background work for this run; the run ends when it is done.
type ActiveRun = { runId: string; source: Submit["source"]; text?: string; target: SessionTarget; retryCancelled?: true;
    last?: { entryId: string; stop: string; text: string }; checking?: SessionManager;
    waiting?: { manager: SessionManager; timer: NodeJS.Timeout } };
type Report = (event: HostEvent) => void;

const MAX_PENDING = 128;
const MAX_NATIVE_QUEUE = 128;
const MAX_RECENT_INPUTS = 4096;
// Backstop recheck of a waiting run in case the extension misses a change event.
const BACKGROUND_RECHECK_MS = 30_000;

export class InputPausedError extends Error {}

function sameTarget(a: SessionTarget, b: SessionTarget) {
    return a.path === b.path && a.id === b.id;
}

function inputKey(input: Delivery) {
    return JSON.stringify([input.target.path, input.target.id, input.inputId]);
}

function isUser(message: unknown): message is Extract<Message, { role: "user" }> {
    return typeof message === "object" && message !== null && (message as Message).role === "user";
}

export class Submissions {
    private readonly work = new AsyncLocalStorage<Submit>();
    private readonly messages = new WeakMap<object, Submit>();
    private readonly deferred = new WeakMap<PromptOptions, Submit>();
    private readonly pending: Delivery[] = [];
    private readonly recent = new Set<string>();
    private readonly cancelled = new Set<string>();
    private admission = Promise.resolve();
    private backlog = 0;
    private admitting?: Submit;
    private starting?: { delivery: Delivery; submission: Submit };
    private current?: { session: AgentSession; target: SessionTarget; prompt: AgentSession["prompt"]; refresh: () => Promise<void> };
    private run?: ActiveRun;
    private pauseOwner?: AbortSignal;
    private background?: Background;
    private state: "open" | "replacing" | "closed" = "open";
    private readonly newId: () => string;
    private readonly now: () => number;
    private readonly report: Report;

    constructor(newId: () => string, now: () => number, report: Report) {
        this.newId = newId;
        this.now = now;
        this.report = report;
    }

    pauseInput(owner: AbortSignal) {
        this.checkAdmission();
        this.pauseOwner = owner;
    }

    resumeInput(owner: AbortSignal) {
        if (this.pauseOwner !== owner) throw new Error("Pi input pause belongs to a different host connection");
        this.pauseOwner = undefined;
    }

    private checkAdmission() {
        if (this.paused) throw new InputPausedError("Pi input is paused for an upgrade");
    }

    get paused() { return Boolean(this.pauseOwner && !this.pauseOwner.aborted); }

    private serialize(action: () => Promise<unknown>) {
        if (this.admitting && this.admitting === this.work.getStore()) return action();
        if (this.backlog >= MAX_PENDING) return Promise.reject(new Error("Input admission queue is full"));
        this.backlog++;
        const result = this.admission.then(action);
        this.admission = result.then(() => {}, () => {}).finally(() => { this.backlog--; });
        return result;
    }

    private record(message: Message, id: string, manager: SessionManager, target: SessionTarget) {
        if (message.role === "assistant" && this.run && sameTarget(this.run.target, target)) {
            const text = message.content.filter((part) => part.type === "text").map((part) => part.text).join("\n");
            this.run.last = { entryId: id, stop: message.stopReason, text };
        }
        if (message.role !== "user") return;
        const input = this.messages.get(message) ?? { inputId: this.newId(), source: "unknown" };
        this.messages.delete(message);
        const data = { inputId: input.inputId, source: input.source, entryId: id };
        manager.appendCustomEntry("pih.input", data);
        const runId = this.run && sameTarget(this.run.target, target) ? this.run.runId : undefined;
        this.report({ type: "input", status: "delivered", target, runId, ...data });
    }

    wrapManager(manager: SessionManager, target: SessionTarget) {
        const append = manager.appendMessage.bind(manager);
        const tracked = (message: Message) => {
            const id = append(message);
            this.record(message, id, manager, target);
            return id;
        };
        return new Proxy(manager, {
            get: (own, prop, receiver) => prop === "appendMessage" ? tracked : Reflect.get(own, prop, receiver),
        });
    }

    private mark(input: Submit | undefined, message: unknown) {
        if (input && isUser(message)) this.messages.set(message, input);
    }

    private started(target: SessionTarget, input: Submit | undefined) {
        const run = this.run;
        if (run && sameTarget(run.target, target)) {
            // New input while the ended turn is still being checked for background work starts its own run.
            if (run.checking && input) this.finish(run.checking, run, "completed");
            else {
                // An extension woke Pi, or input arrived, while the run waited: it continues the same run.
                this.stopWaiting(run);
                return;
            }
        }
        const runId = input?.inputId ?? this.newId();
        this.run = { runId, source: input?.source ?? "unknown", text: input?.text, target };
        this.report({ type: "run_start", target, runId });
    }

    private settled(manager: SessionManager, target: SessionTarget, aborted: boolean) {
        const run = this.run;
        if (!run || !sameTarget(run.target, target)) return;
        const stop = run.last?.stop;
        const outcome = aborted || run.retryCancelled || stop === "aborted" ? "aborted" :
            stop === "stop" || stop === "length" ? "completed" : "error";
        const background = this.background;
        if (outcome !== "completed" || !background?.present) return this.finish(manager, run, outcome);
        run.checking = manager;
        void background.pending().then((live) => this.afterCheck(manager, run, live), () => this.afterCheck(manager, run, 0));
    }

    private afterCheck(manager: SessionManager, run: ActiveRun, live: number) {
        run.checking = undefined;
        // A turn that started meanwhile settles and checks again.
        if (this.run !== run || !this.current?.session.isIdle) return;
        if (!live) return this.finish(manager, run, "completed");
        if (run.waiting) return;
        this.progress(run);
        const timer = setInterval(() => this.recheck(), BACKGROUND_RECHECK_MS);
        timer.unref();
        run.waiting = { manager, timer };
        this.schedulePump();
    }

    private stopWaiting(run: ActiveRun) {
        if (run.waiting) clearInterval(run.waiting.timer);
        run.waiting = undefined;
    }

    // recheck ends a waiting run whose background work finished without waking Pi.
    private recheck() {
        const run = this.run;
        if (!run?.waiting || !this.background) return;
        const { manager } = run.waiting;
        void this.background.pending().then((live) => {
            if (this.run === run && run.waiting && !live && this.current?.session.isIdle) this.finish(manager, run, "completed");
        }, () => {});
    }

    watchBackground(background: Background) {
        this.background = background;
        const off = background.onChange(() => this.recheck());
        return () => {
            off();
            if (this.background === background) this.background = undefined;
        };
    }

    private finish(manager: SessionManager, run: ActiveRun, outcome: "completed" | "aborted" | "error") {
        this.stopWaiting(run);
        this.run = undefined;
        this.expireSteering(run);
        if (outcome === "error") this.progress(run);
        const data = { runId: run.runId, entryId: run.last?.entryId ?? null, outcome } as const;
        if (run.last) manager.appendCustomEntry("pih.run", data);
        this.report({ type: "run_end", target: run.target, ...data });
        this.schedulePump();
    }

    private progress(run: ActiveRun) {
        if (!run.last?.text.trim()) return;
        this.report({ type: "run_progress", target: run.target, runId: run.runId, text: run.last.text });
        run.last.text = "";
    }

    private expireSteering(run: ActiveRun) {
        for (let i = this.pending.length - 1; i >= 0; i--) {
            const input = this.pending[i];
            if (input.expectedRun !== run.runId || !sameTarget(input.target, run.target)) continue;
            this.pending.splice(i, 1);
            this.recent.delete(inputKey(input));
            this.report({ type: "input", status: "steer_expired", source: "teams", target: run.target, inputId: input.inputId });
        }
    }

    private takeBoundary(target: SessionTarget) {
        const index = this.pending.findIndex((input) => input !== this.starting?.delivery && input.mode !== "follow_up" && sameTarget(input.target, target));
        if (index < 0) return [];
        const [input] = this.pending.splice(index, 1);
        const message = { role: "user", content: [{ type: "text", text: input.text }, ...(input.images ?? [])],
            timestamp: this.now() } as Extract<Message, { role: "user" }>;
        this.mark({ inputId: input.inputId, source: "teams", text: input.text }, message);
        return [message];
    }

    private installAgent(session: AgentSession, target: SessionTarget) {
        const agent = session.agent;
        const prepare = agent.prepareNextTurnWithContext;
        agent.prepareNextTurnWithContext = async (turn, signal) => {
            const snapshot = await prepare?.call(agent, turn, signal);
            if (signal?.aborted || this.state !== "open" || !this.current || !sameTarget(this.current.target, target)) return snapshot;
            const messages = this.takeBoundary(target);
            return messages.length ? { ...snapshot, messages: [...(snapshot?.messages ?? []), ...messages] } : snapshot;
        };
        const prompt = agent.prompt.bind(agent);
        agent.prompt = (input, images?) => {
            const submission = this.work.getStore();
            if (submission?.cancelled) {
                submission.restoreNextTurn?.();
                return Promise.resolve();
            }
            for (const message of Array.isArray(input) ? input : [input]) this.mark(submission, message);
            return prompt(input, images);
        };
        for (const method of ["steer", "followUp"] as const) {
            const enqueue = agent[method].bind(agent);
            agent[method] = (message) => {
                if (agent.peekQueuedMessages().length >= MAX_NATIVE_QUEUE) throw new Error("Pi input queue is full");
                this.mark(this.work.getStore(), message);
                enqueue(message);
            };
        }
    }

    private submitPrompt(session: AgentSession, native: AgentSession["prompt"], text: string,
        options: PromptOptions | undefined, input: Submit, lane: "serialize" | "admitted" = "serialize") {
        const admit = Promise.withResolvers<Disposition>();
        const done = Promise.withResolvers<void>();
        const config: PromptOptions = {
            ...options,
            preflightResult: (status) => {
                admit.resolve(status);
                options?.preflightResult?.(status);
            },
        };
        this.deferred.set(config, input);
        const start = async () => {
            this.checkCurrent(session);
            await this.withAdmission(input, async () => {
                if (input.source === "tui" && config.streamingBehavior === undefined) config.streamingBehavior = "steer";
                const turn = native(text, config);
                void turn.then(done.resolve, (error) => {
                    admit.reject(error);
                    done.reject(error);
                });
                const status = await admit.promise;
                if (status === "handled" && !input.cancelled) this.reportInput(input, "handled");
            });
        };
        const active = lane === "admitted" ? start() : this.serialize(start);
        void active.catch((error) => {
            admit.reject(error);
            done.reject(error);
        });
        return { done: done.promise, admitted: admit.promise };
    }

    private async withAdmission<T>(input: Submit, act: () => Promise<T>) {
        const prior = this.admitting;
        this.admitting = input;
        try {
            return await this.work.run(input, act);
        } finally {
            this.admitting = prior;
        }
    }

    use(session: AgentSession, target: SessionTarget, refresh: () => Promise<void>) {
        this.installAgent(session, target);
        const prompt = session.prompt.bind(session);
        session.prompt = async (text, options) => {
            const existing = options && this.deferred.get(options);
            if (existing) return this.work.run(existing, () => prompt(text, options));
            this.checkAdmission();
            const input = { inputId: this.newId(), source: "tui", text } as const;
            const submission = this.submitPrompt(session, prompt, text, options, input);
            void submission.admitted.catch(() => {});
            return submission.done;
        };
        const methods = new Map();
        methods.set("executeBash", async (...args: Parameters<AgentSession["executeBash"]>) => {
            this.checkAdmission();
            return session.executeBash(...args);
        });
        methods.set("navigateTree", async (...args: Parameters<AgentSession["navigateTree"]>) => {
            try {
                return await session.navigateTree(...args);
            } finally {
                this.schedulePump();
            }
        });
        for (const name of ["steer", "followUp"] as const) {
            methods.set(name, (text: string, images?, options?) =>
                this.submitQueued(session, name, text, images, options));
        }
        const proxy = new Proxy(session, {
            get: (own, prop, receiver) => methods.get(prop) ?? Reflect.get(own, prop, receiver),
        });
        session.subscribe((event) => this.onEvent(session, target, event));
        this.current = { session: proxy, target, prompt, refresh };
        this.cancelled.clear();
        this.failDisplaced(target);
        return proxy;
    }

    private onEvent(session: AgentSession, target: SessionTarget, event: Parameters<Parameters<AgentSession["subscribe"]>[0]>[0]) {
        switch (event.type) {
            case "agent_start":
                this.started(target, this.work.getStore());
                break;
            case "turn_start":
                if (this.run && sameTarget(this.run.target, target)) this.progress(this.run);
                break;
            case "agent_settled":
                this.settled(session.sessionManager, target, event.aborted);
                break;
            case "compaction_end":
                this.schedulePump();
                break;
            case "queue_update":
                this.report({ type: "session_event", target,
                    event: { type: event.type, steering: event.steering.length, followUp: event.followUp.length } });
                break;
            case "auto_retry_end":
                if (!event.success && event.finalError === "Retry cancelled" && this.run && sameTarget(this.run.target, target)) {
                    this.run.retryCancelled = true;
                }
                this.report({ type: "session_event", target, event });
                break;
            case "auto_retry_start":
                this.report({ type: "session_event", target, event });
                break;
        }
    }

    private async submitQueued(session: AgentSession, name: "steer" | "followUp", text: string, images?, options?) {
        this.checkAdmission();
        const input = { inputId: this.newId(), source: "tui", text } as const;
        return this.serialize(async () => {
            this.checkCurrent(session);
            const disposition = await this.withAdmission(input, () => session[name](text, images, options));
            if (disposition === "handled") this.reportInput(input, "handled");
            return disposition;
        });
    }

    private checkCurrent(session: AgentSession) {
        const current = this.current;
        if (this.state === "closed" || !current || session.sessionManager !== current.session.sessionManager ||
            session.sessionId !== current.target.id) throw new Error("Session changed before admission");
    }

    private reportInput(input: Submit, status: "handled" | "failed") {
        this.report({ type: "input", inputId: input.inputId, source: input.source, status });
    }

    private failDisplaced(target: SessionTarget) {
        for (const input of this.pending.splice(0)) {
            if (sameTarget(input.target, target)) this.pending.push(input);
            else {
                this.recent.delete(inputKey(input));
                this.report({ type: "input", source: "teams", status: "wrong_target", inputId: input.inputId, target: input.target });
            }
        }
    }

    deliver(input: Delivery) {
        this.checkAdmission();
        if (this.state === "closed") throw new Error("Host is closing");
        if (!this.current || !sameTarget(this.current.target, input.target)) return "wrong_target";
        const key = inputKey(input);
        if (this.recent.has(key)) return "already_admitted";
        if (input.expectedRun !== undefined && input.expectedRun !== this.run?.runId) return "steer_expired";
        if (this.pending.length >= MAX_PENDING) throw new Error("Teams input queue is full");
        if (this.recent.size === MAX_RECENT_INPUTS) this.recent.delete(this.recent.values().next().value!);
        this.recent.add(key);
        this.pending.push(input);
        this.schedulePump();
        return "queued";
    }

    private schedulePump() {
        this.work.exit(() => setImmediate(() => this.pump()));
    }

    private pump() {
        const current = this.current;
        if (this.state !== "open" || !current || !current.session.isIdle || this.blocking || !this.pending.length) return;
        void this.serialize(async () => {
            if (this.state !== "open" || this.current !== current || !current.session.isIdle || this.blocking) return;
            const input = this.pending[0];
            if (!input) return;
            await this.startTeams(input, current);
        }).catch((error) => this.report({ type: "fault", message: String(error) }));
    }

    private async startTeams(input: Delivery, current: NonNullable<Submissions["current"]>) {
        const submission: Submit = { inputId: input.inputId, source: "teams", text: input.text };
        try {
            await current.refresh();
        } catch (error) {
            if (this.removePending(input)) this.failStart(submission, error);
            this.schedulePump();
            return;
        }
        if (!this.pending.includes(input) || this.state !== "open" || this.current !== current ||
            !current.session.isIdle || this.blocking) return;
        const queues = current.session as unknown as NextTurn;
        const nextTurn = queues._pendingNextTurnMessages;
        // Pi moves its next-turn messages to the starting prompt before it calls Agent.prompt.
        submission.restoreNextTurn = () => {
            if (nextTurn && queues._pendingNextTurnMessages?.length === 0) queues._pendingNextTurnMessages = nextTurn;
        };
        this.starting = { delivery: input, submission };
        const result = this.submitPrompt(current.session, current.prompt, input.text, {
            images: input.images, source: "rpc", expandPromptTemplates: false,
            preflightResult: () => { this.removePending(input); },
        }, submission, "admitted");
        void result.done.then(() => this.schedulePump(), (error) => {
            if (!submission.cancelled) this.failStart(submission, error);
            this.schedulePump();
        });
        try {
            await result.admitted;
        } catch {
            // The native completion handler reports the admission error.
        } finally {
            this.starting = undefined;
            this.removePending(input);
        }
    }

    private removePending(input: Delivery) {
        const index = this.pending.indexOf(input);
        if (index < 0) return false;
        this.pending.splice(index, 1);
        return true;
    }

    private failStart(submission: Submit, error: unknown) {
        this.reportInput(submission, "failed");
        this.report({ type: "fault", message: String(error) });
    }

    // A waiting run does not block new input: it starts a turn that joins the run.
    private get blocking() { return Boolean(this.run && !this.run.waiting); }

    get target() { return this.current?.target; }
    get runSource() {
        return this.run && this.current && sameTarget(this.run.target, this.current.target) ? this.run.source : undefined;
    }

    get busy() {
        const session = this.current?.session;
        return Boolean(this.run || this.pending.length || this.backlog || session && (!session.isIdle || session.isBashRunning));
    }

    async cancel(target: SessionTarget, selector: string) {
        const current = this.current;
        if (!current || !sameTarget(current.target, target)) throw new Error("Session target changed");
        const running = this.run && { inputId: this.run.runId, text: this.run.text ?? "" };
        const result = selectCancel(selector, this.pending, running, this.cancelled);
        for (const id of [...result.queued, ...(result.running ? [result.running] : [])]) {
            if (this.cancelled.size === MAX_RECENT_INPUTS) this.cancelled.delete(this.cancelled.values().next().value!);
            this.cancelled.add(id.toLowerCase());
        }
        const ids = new Set(result.queued);
        if (this.starting && ids.has(this.starting.delivery.inputId)) this.starting.submission.cancelled = true;
        this.pending.splice(0, this.pending.length, ...this.pending.filter((input) => !ids.has(input.inputId)));
        const run = this.run;
        if (result.running && run?.waiting) {
            const { manager } = run.waiting;
            // No longer waiting: a change event during the stop must not end the run as completed.
            this.stopWaiting(run);
            await this.background?.stop();
            if (this.run === run) this.finish(manager, run, "aborted");
        } else if (result.running) {
            await current.session.abort();
            if (this.state === "open" && this.current === current) {
                void continueQueue(current.session, this.report).catch((error) =>
                    this.report({ type: "fault", message: String(error) }));
            }
        }
        return result;
    }

    async replaceRuntime<T>(replace: () => Promise<T>) {
        if (this.state !== "open") throw new Error("Session transition is in progress");
        this.state = "replacing";
        try {
            return await replace();
        } finally {
            if (this.state === "replacing") {
                this.state = "open";
                this.schedulePump();
            }
        }
    }

    close() {
        this.state = "closed";
        if (this.run) this.stopWaiting(this.run);
        if (this.starting) this.starting.submission.cancelled = true;
        for (const input of this.pending.splice(0)) this.reportInput({ ...input, source: "teams" }, "failed");
    }
}
