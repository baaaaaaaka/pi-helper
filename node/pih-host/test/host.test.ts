import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { createSessionLeases } from "../../pih-control/src/session-lease.ts";
import { saveCheckpoint } from "../src/checkpoint.ts";
import { createHost } from "../src/host.ts";
import type { HostOptions } from "../src/host.ts";
import { DEADLINE, fixture, native, pi } from "./fixture.ts";
import { piEntry } from "./paths.ts";
import type { HostEvent, Request, TerminalEvent } from "../src/protocol.ts";

const MAX_EVENTS = 4096;
const timeout = { timeout: DEADLINE };

function eventLog<T>() {
    const events: T[] = [];
    const waiters = new Set<(event: T) => void>();
    return {
        events,
        add(event: T) {
            assert.ok(events.length < MAX_EVENTS);
            events.push(event);
            for (const waiter of waiters) waiter(event);
            return true;
        },
        find(match: (event: T) => boolean) {
            const known = events.find(match);
            if (known) return Promise.resolve(known);
            return new Promise<T>((resolve) => {
                const inspect = (event: T) => {
                    if (!match(event)) return;
                    waiters.delete(inspect);
                    resolve(event);
                };
                waiters.add(inspect);
            });
        },
    };
}

async function hosted(t, setup = async (_f) => {}, configure?: (f) => Partial<HostOptions>) {
    const f = await fixture(t);
    await setup(f);
    const out = eventLog<HostEvent>();
    const tty = eventLog<TerminalEvent>();
    const host = await createHost({
        ...processIdentity("pih-test", process.pid), now: () => 1, nonce: randomUUID,
        piEntry, agentDir: f.agentDir,
        cwd: f.cwd, sessionRoot: dirname(f.path), sessionFile: f.path, report: out.add, ...configure?.(f),
    });
    f.cleanup(() => host.close());
    const command = (q: Omit<Request, "id">) => host.command({ ...q, id: randomUUID() }, tty.add);
    const includeFile = async () => (await readFile(f.path, "utf8")).trimEnd().split("\n").map(JSON.parse);
    const ended = (id: string) => out.find((e) => e.type === "run_end" && e.runId === id);
    const deliver = (inputId: string, text: string, mode?: "follow_up") =>
        command({ type: "deliver", target: host.target, inputId, text, mode });
    const input = (data: string) => command({ type: "terminal_input", data });
    return { f, host, out, tty, command, includeFile, ended, deliver, input };
}

test("Pi quit releases its lease before native exit", timeout, async (t) => {
    const x = await hosted(t);
    const options = { ...processIdentity("different-host", process.pid), nonce: randomUUID, now: () => 1 };
    const acquire = () => createSessionLeases(dirname(x.f.path), options).acquire("path", x.f.path);
    assert.throws(acquire, { code: "EBUSY" });
    const nativeExit = new Error("native exit");
    const exit = t.mock.method(process, "exit", (code) => {
        assert.equal(code, 0);
        throw nativeExit;
    });
    try {
        await assert.rejects(Reflect.get(x.host, "parts").mode.shutdown(), (error) => error === nativeExit);
        acquire().release();
    } finally {
        exit.mock.restore();
    }
});

test("a recovered draft is already present when Pi accepts startup edits", timeout, async (t) => {
    const nativeInit = pi.InteractiveMode.prototype.init;
    t.mock.method(pi.InteractiveMode.prototype, "init", async function () {
        const starting = !this.isInitialized;
        await nativeInit.call(this);
        if (starting) this.editor.setText(this.editor.getText() + " typed during startup");
    });
    const x = await hosted(t, async (f) => {
        const session = pi.SessionManager.open(f.path, undefined, f.cwd);
        saveCheckpoint(f.root, f.path, session, "saved draft", "fixture");
    }, (f) => ({ restore: true, stateDir: f.root }));
    const { input } = Reflect.get(x.host, "parts");
    assert.equal(input.draft(), "saved draft typed during startup");
});

test("P1-2 attaches a complete fullscreen frame and suspends only the client", timeout, async (t) => {
    const x = await hosted(t);
    await x.command({ type: "attach", columns: 91, rows: 27 });
    await x.tty.find((event) => event.type === "frame_ready");
    const initial = x.tty.events.filter((e) => e.type === "terminal_output").map((e) => e.data).join("");
    assert.ok(initial.includes("\x1b[?1049h"));
    assert.ok(initial.includes("\x1b[2J"));
    await x.input("\x1a");
    assert.ok(x.tty.events.some((e) => e.type === "terminal_closed" && e.reason === "suspend"));
    await x.f.command({ op: "reply", text: "without a client", pause: "teams" });
    await x.deliver("turn-1", "background");
    await x.f.command({ op: "wait", pause: "teams" });
    const active = await x.command({ type: "idle_check" });
    assert.equal(active.runSource, "teams");
    assert.deepEqual(active.target, x.host.target);
    await x.f.command({ op: "release", pause: "teams" });
    await x.ended("turn-1");
    assert.equal((await x.command({ type: "idle_check" })).runSource, undefined);
    const offset = x.tty.events.length;
    await x.command({ type: "attach", columns: 91, rows: 27 });
    await x.tty.find((e) => e.type === "frame_ready" && x.tty.events.indexOf(e) >= offset);
    const replay = x.tty.events.slice(offset).filter((e) => e.type === "terminal_output").map((e) => e.data).join("");
    assert.match(replay, /without a client/);
});

test("P1-4 transformed tty input and matching Teams inputs get distinct entries", timeout, async (t) => {
    const x = await hosted(t, async (f) => {
        await writeFile(join(f.cwd, ".pi", "extensions", "rewrite.ts"), `
          export default pi => {
             let calls = 0;
             pi.on("input", event => {
                 if (event.text !== "X") return;
                 pi.appendEntry("probe.count", { calls: ++calls });
                 return { action: "transform", text: "same" };
             });
          };
        `);
    });
    await x.command({ type: "attach", columns: 91, rows: 27 });
    await x.f.command({ op: "reply", pause: "first", tool: "read", arguments: '{"path":"AGENTS.md"}' });
    await x.f.command({ op: "reply", text: "complete" });
    await x.input("X");
    await x.input("\r");
    await x.f.command({ op: "wait", pause: "first" });
    await x.deliver("turn-2", "same");
    assert.equal((await x.command({ type: "idle_check" })).runSource, "tui");
    await x.f.command({ op: "release", pause: "first" });
    await x.out.find((event) => event.type === "run_end");
    const entries = await x.includeFile();
    const maps = entries.filter((e) => e.customType === "pih.input").map((e) => e.data);
    assert.deepEqual(maps.map((e) => [e.source, entries.find((entry) => entry.id === e.entryId).message.content[0].text]),
        [["tui", "same"], ["teams", "same"]]);
    assert.equal(maps[1].inputId, "turn-2");
    assert.notEqual(maps[0].entryId, maps[1].entryId);
    assert.equal(entries.filter((e) => e.customType === "probe.count").length, 1);
});

test("P1-5 queued and running cancellation select exactly one input", timeout, async (t) => {
    const x = await hosted(t);
    const target = x.host.target;
    await x.f.command({ op: "reply", pause: "first" });
    await x.deliver("turn-1", "running");
    await x.f.command({ op: "wait", pause: "first" });
    await x.deliver("turn-2", "keep", "follow_up");
    await x.deliver("turn-3", "drop");
    const cancel = (selector: string) => x.command({ type: "cancel", target, selector });
    assert.deepEqual(await cancel("last"), { queued: ["turn-3"],
        reply: "turn canceled: `turn-3`\n\n**Canceled prompt:**\ndrop\n\n**Still queued:**\n1. keep" });
    await x.f.command({ op: "reply", text: "kept" });
    assert.deepEqual(await cancel("running"), { running: "turn-1", queued: [],
        reply: "cancel requested for running turn: `turn-1`\n\n**Prompt being canceled:**\nrunning\n\n**Still queued:**\n1. keep" });
    assert.equal((await x.ended("turn-1")).outcome, "aborted");
    assert.equal((await x.ended("turn-2")).outcome, "completed");
    const request = await x.f.command({ op: "request", seq: 2 });
    assert.equal(JSON.stringify(request.messages).includes("drop"), false);
    assert.ok(JSON.stringify(request.messages).includes("keep"));
});

test("pinned Teams input expires when the run ends without another boundary", timeout, async (t) => {
    const x = await hosted(t);
    const target = x.host.target;
    const steer = (inputId: string, expectedRun: string) =>
        x.command({ type: "deliver", target, inputId, mode: "steer", expectedRun, text: "must not launch" });
    await x.f.command({ op: "reply", pause: "first", text: "final" });
    await x.deliver("current", "running");
    await x.f.command({ op: "wait", pause: "first" });
    assert.deepEqual(await steer("wrong", "previous"), { status: "steer_expired" });
    assert.deepEqual(await steer("pinned", "current"), { status: "queued" });
    await x.f.command({ op: "release", pause: "first" });
    await x.out.find((e) => e.type === "input" && e.status === "steer_expired" && e.inputId === "pinned");
    assert.equal((await x.ended("current")).outcome, "completed");
    assert.equal((await x.includeFile()).some((e) => e.data?.inputId === "pinned"), false);
    await x.f.command({ op: "reply", text: "continued" });
    assert.deepEqual(await x.deliver("pinned", "requeued after expiry"), { status: "queued" });
    assert.deepEqual(await x.deliver("pinned", "requeued after expiry"), { status: "already_admitted" });
    assert.equal((await x.ended("pinned")).outcome, "completed");
    assert.equal((await x.includeFile()).filter((e) => e.data?.inputId === "pinned").length, 1);
});

test("P1-6 final uses the actual assistant entry after settle-time extension entries", timeout, async (t) => {
    const x = await hosted(t, async (f) => {
        await writeFile(join(f.cwd, ".pi", "extensions", "settle.ts"), `
          export default pi => pi.on("agent_settled", () => pi.appendEntry("probe.settled", { data: "visible only in history" }));
        `);
    });
    await x.f.command({ op: "reply", text: "Checking the project files", tool: "read", arguments: '{"path":"AGENTS.md"}' });
    await x.f.command({ op: "reply", text: "final one" });
    await x.f.command({ op: "reply", text: "final two" });
    await x.deliver("turn-1", "first");
    await x.ended("turn-1");
    await x.deliver("turn-2", "second");
    await x.ended("turn-2");
    const entries = await x.includeFile();
    const runs = entries.filter((e) => e.customType === "pih.run").map((e) => e.data);
    assert.deepEqual(x.out.events.filter((event) => event.type === "run_progress").map(({ runId, text }) => [runId, text]),
        [["turn-1", "Checking the project files"]]);
    assert.deepEqual(runs.map((e) => [e.runId, e.outcome, entries.find((entry) =>
        entry.id === e.entryId).message.content[0].text]),
    [["turn-1", "completed", "final one"], ["turn-2", "completed", "final two"]]);
    const third = await x.f.command({ op: "request", seq: 3 });
    assert.equal(JSON.stringify(third).includes("visible only in history"), false);
});

test("P1-6 Pi retries a transient stream error inside one hosted run", timeout, async (t) => {
    const x = await hosted(t, async (f) => {
        const path = join(f.agentDir, "settings.json");
        const settings = JSON.parse(await readFile(path, "utf8"));
        settings.retry = { enabled: true, maxRetries: 1, baseDelayMs: 0 };
        await writeFile(path, JSON.stringify(settings));
    });
    await x.f.command({ op: "reply", error: "overloaded_error" });
    await x.f.command({ op: "reply", text: "retry completed" });
    await x.deliver("retry", "retry probe");
    const end = await x.ended("retry");
    assert.equal(end.outcome, "completed");
    const retries = x.out.events.filter((e) => e.type === "session_event").map((e) => e.event);
    assert.ok(retries.some((e) => e.type === "auto_retry_start" && e.attempt === 1));
    assert.ok(retries.some((e) => e.type === "auto_retry_end" && e.success));
    assert.equal(x.out.events.filter((e) => e.type === "run_end").length, 1);
    const entries = await x.includeFile();
    assert.equal(entries.filter((e) => e.customType === "pih.run").length, 1);
    assert.equal(entries.find((e) => e.id === end.entryId)?.message.content[0].text, "retry completed");
});

test("P1-1 hosted trust, tools, provider request and thinking match native Pi", timeout, async (t) => {
    let first;
    const x = await hosted(t, async (f) => {
        new pi.ProjectTrustStore(f.agentDir).set(f.cwd, false);
        await writeFile(join(f.cwd, ".pi", "extensions", "restrict.ts"),
            'export default pi => pi.on("input", () => ({action:"transform", text:"not loaded"}));');
        await f.command({ op: "reply", text: "first" });
        await native(f, "--no-approve", "-p", "--session", f.path, "probe");
        first = await f.command({ op: "request", seq: 1 });
    });
    await x.f.command({ op: "reply", text: "second" });
    await x.deliver("turn-1", "probe");
    await x.ended("turn-1");
    const second = await x.f.command({ op: "request", seq: 2 });
    assert.equal(first.model, second.model);
    assert.equal(first.reasoning_effort, second.reasoning_effort);
    assert.deepEqual(first.tools, second.tools);
    assert.deepEqual(first.messages[0], second.messages[0]);
    assert.deepEqual(first.messages.at(-1), second.messages.at(-1));
    assert.equal(new pi.ProjectTrustStore(x.f.agentDir).get(x.f.cwd), false);
});

test("P1-2 changing TUI mode in settings leaves busy host in fullscreen", timeout, async (t) => {
    const x = await hosted(t);
    const path = join(x.f.agentDir, "settings.json");
    const readMode = async () => JSON.parse(await readFile(path, "utf8")).tuiMode;
    const prior = await readMode();
    await x.command({ type: "attach", columns: 120, rows: 35 });
    await x.tty.find((event) => event.type === "frame_ready");
    await x.f.command({ op: "reply", pause: "running", text: "done" });
    await x.deliver("turn-1", "busy");
    await x.f.command({ op: "wait", pause: "running" });
    const start = x.tty.events.length;
    await x.input("/settings");
    await x.input("\r");
    await x.tty.find((e) => e.type === "terminal_output" && e.data.includes("Auto-compact"));
    await x.input("TUI mode");
    await x.tty.find((e) => e.type === "terminal_output" && e.data.includes("Interface layout"));
    await x.input("\r");
    await x.tty.find((e) => e.type === "terminal_output" && e.data.includes("Close active overlays"));
    assert.equal(await readMode(), prior);
    assert.ok(!x.tty.events.slice(start).some((e) => e.type === "terminal_output" && e.data.includes("\x1b[?1049l")));
    await x.f.command({ op: "release", pause: "running" });
    await x.ended("turn-1");
});

test("P1-4 replacing a session with the same Pi ID fences the previous path", timeout, async (t) => {
    let other;
    const x = await hosted(t, async (f) => {
        const cwd = join(f.root, "project-B");
        await mkdir(cwd);
        await mkdir(dirname(f.path), { recursive: true });
        other = join(dirname(f.path), "project-B.jsonl");
        const header = { type: "session", version: 3, id: "shared-id", timestamp: "2000-01-01T00:00:00.000Z" };
        await writeFile(f.path, JSON.stringify({ ...header, cwd: f.cwd }) + "\n");
        await writeFile(other, JSON.stringify({ ...header, cwd }) + "\n");
        await writeFile(join(f.cwd, ".pi", "extensions", "switch.ts"), `
            export default pi => pi.registerCommand("probe-switch", {
                handler: async (_args, ctx) => { await ctx.switchSession(${JSON.stringify(other)}); }
            });
        `);
    });
    const first = x.host.target;
    await x.f.command({ op: "reply", text: "project A" });
    await x.deliver("turn-1", "A only");
    await x.ended("turn-1");
    await x.command({ type: "attach", columns: 100, rows: 30 });
    await x.input("/probe-switch");
    await x.input("\r");
    await x.out.find((e) => e.type === "ready" && e.target.path === other);
    assert.equal(x.host.target.id, first.id);
    assert.deepEqual(await x.command({ type: "deliver", target: first, inputId: "stale", text: "must not reach B" }),
        { status: "wrong_target" });
    await x.f.command({ op: "reply", text: "project B" });
    await x.deliver("turn-2", "B only");
    const final = await x.ended("turn-2");
    const second = await x.f.command({ op: "request", seq: 2 });
    const body = JSON.stringify(second.messages);
    assert.ok(body.includes("B only") && !body.includes("A only") && !body.includes("must not reach B"));
    assert.deepEqual(await x.command({ type: "fork_point", target: x.host.target, runId: "turn-2" }),
        { target: x.host.target, entryId: final.entryId });
    assert.deepEqual(await x.command({ type: "fork_point", target: x.host.target, runId: "turn-1" }),
        { target: x.host.target, entryId: null });
});

test("P1-4 an extension input submitted at settlement reaches the next model request", timeout, async (t) => {
    const x = await hosted(t, async (f) => {
        await writeFile(join(f.cwd, ".pi", "extensions", "defer.ts"), `
            export default pi => {
                let sent = false;
                pi.on("agent_settled", () => {
                    if (sent) return;
                    sent = true;
                    pi.sendUserMessage("deferred user");
                });
            };
        `);
    });
    await x.f.command({ op: "reply", text: "first" });
    await x.f.command({ op: "reply", text: "second" });
    await x.deliver("turn-1", "start");
    const input = await x.out.find((e) => e.type === "input" && e.source === "tui");
    assert.equal(input.status, "delivered");
    assert.equal((await x.ended(input.inputId)).outcome, "completed");
    const second = await x.f.command({ op: "request", seq: 2 });
    assert.ok(JSON.stringify(second.messages).includes("deferred user"));
});

test("a run waits for pi-subagents background work and ends after the extension wakes Pi", timeout, async (t) => {
    const x = await hosted(t, async (f) => {
        await writeFile(join(f.cwd, ".pi", "extensions", "background.ts"), `
            export default pi => {
                let live = false, started = false;
                pi.events.on("subagents:rpc:v1:request", (request) => {
                    const runs = live ? [{ id: "run-1", state: "running" }] : [];
                    pi.events.emit("subagents:rpc:v1:reply:" + request.requestId,
                        { version: 1, requestId: request.requestId, success: true, data: { asyncSnapshot: { runs } } });
                });
                pi.on("agent_settled", () => {
                    if (started) return;
                    started = true;
                    live = true;
                    setTimeout(() => {
                        live = false;
                        pi.events.emit("subagent:async-complete", { id: "run-1" });
                        pi.sendMessage({ customType: "subagent-notify", content: "run-1 finished", display: true }, { triggerTurn: true });
                    }, 300);
                });
                pi.on("session_start", () => pi.events.emit("subagents:rpc:v1:ready", {}));
            };
        `);
    });
    await x.f.command({ op: "reply", text: "started a background subagent" });
    await x.f.command({ op: "reply", text: "final answer after the subagent" });
    await x.deliver("turn-1", "start");
    const progress = await x.out.find((e) => e.type === "run_progress" && e.runId === "turn-1");
    assert.equal(progress.text, "started a background subagent");
    const end = await x.ended("turn-1");
    assert.equal(end.outcome, "completed");
    const entries = await x.includeFile();
    const final = entries.find((e) => e.id === end.entryId);
    assert.ok(JSON.stringify(final.message.content).includes("final answer after the subagent"));
    assert.equal(x.out.events.filter((e) => e.type === "run_start").length, 1);
});

test("P1-5 native follow-up preserves image content and custom details after abort", timeout, async (t) => {
    const image = { type: "image", mimeType: "image/png",
        data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC" };
    const x = await hosted(t, async (f) => {
        await writeFile(join(f.cwd, ".pi", "extensions", "queue.ts"), `
            export default pi => pi.registerCommand("probe-queue", {
                handler: async () => {
                    pi.sendMessage({ customType: "probe.details", content: "custom", display: true, details: { keep: 7 } },
                        { deliverAs: "followUp", triggerTurn: true });
                    pi.sendUserMessage([{ type: "text", text: "native image" }, ${JSON.stringify(image)}],
                        { deliverAs: "followUp" });
                }
            });
        `);
    });
    await x.command({ type: "attach", columns: 100, rows: 30 });
    await x.f.command({ op: "reply", pause: "running" });
    await x.deliver("turn-1", "original");
    await x.f.command({ op: "wait", pause: "running" });
    await x.deliver("turn-2", "canceled steer");
    await x.input("/probe-queue");
    await x.input("\r");
    await x.out.find((e) => e.type === "session_event" && e.event.type === "queue_update" && e.event.followUp > 0);
    await x.command({ type: "cancel", target: x.host.target, selector: "queued" });
    await x.f.command({ op: "reply", text: "custom final" });
    await x.f.command({ op: "reply", text: "image final" });
    await x.command({ type: "cancel", target: x.host.target, selector: "running" });
    await x.out.find((e) => e.type === "run_end" && e.outcome === "completed");
    const entries = await x.includeFile();
    assert.deepEqual(entries.filter((e) => e.customType === "probe.details").map((e) => e.details), [{ keep: 7 }]);
    const users = entries.filter((e) => e.message?.role === "user");
    const images = users.flatMap((e) => e.message.content.filter((part) => part.type === "image"));
    assert.deepEqual(images, [image]);
    const request = await x.f.command({ op: "request", seq: 3 });
    assert.equal(JSON.stringify(request.messages).split(image.data).length - 1, 1);
    assert.ok(!JSON.stringify(users).includes("canceled steer"));
});

test("a full Teams queue still recognizes an admitted input", timeout, async (t) => {
    const x = await hosted(t);
    await x.f.command({ op: "reply", pause: "full-queue", text: "first reply" });
    await x.deliver("active", "active input");
    await x.f.command({ op: "wait", pause: "full-queue" });
    try {
        const queueCapacity = 128;
        for (let i = 0; i < queueCapacity; i++) {
            assert.deepEqual(await x.deliver("queued-" + i, "queued input"), { status: "queued" });
        }
        assert.deepEqual(await x.deliver("active", "duplicate"), { status: "already_admitted" });
        assert.deepEqual(await x.deliver("queued-0", "duplicate"), { status: "already_admitted" });
        await assert.rejects(x.deliver("overflow", "new input"), /queue is full/);
    } finally {
        await x.f.command({ op: "release", pause: "full-queue" });
    }
});

test("a terminal can answer a session_start prompt before startup completes", timeout, async (t) => {
    const f = await fixture(t);
    let interactive: Awaited<ReturnType<typeof createHost>> | undefined;
    const stop = new AbortController();
    t.after(() => stop.abort());
    const question = Promise.withResolvers<void>();
    const answer = Promise.withResolvers<string>();
    const started = createHost({
        ...processIdentity("pih-test", process.pid), now: () => 1, nonce: randomUUID,
        piEntry, agentDir: f.agentDir, cwd: f.cwd, sessionRoot: dirname(f.path), sessionFile: f.path,
        onInteractive(host) { interactive = host; },
        report(event) {
            if (event.type === "session_event" && event.event.type === "ui_prompt_start") question.resolve();
        },
        extensionFactories: [(api) => {
            api.on("session_start", async (_event, ctx) => {
                answer.resolve((await ctx.ui.select("Startup question", ["selected"], { signal: stop.signal })) ?? "cancelled");
            });
        }],
    });
    void started.catch(question.reject);
    await question.promise;
    const host = interactive;
    assert.ok(host, "terminal endpoint was unavailable during startup");
    f.cleanup(() => host.close());
    const client = () => true;
    await host.command({ id: "attach", type: "attach", columns: 80, rows: 24 }, client);
    await host.command({ id: "answer", type: "terminal_input", data: "\r" }, client);
    assert.equal(await answer.promise, "selected");
    await started;
});

test("extension next-turn input prevents idle reclaim without blocking upgrade", timeout, async (t) => {
    const x = await hosted(t, async (f) => {
        await writeFile(join(f.cwd, ".pi", "extensions", "queued.ts"), `
            export default pi => pi.on("session_start", () => {
                pi.sendMessage({ customType: "probe", content: "next turn", display: true }, { deliverAs: "nextTurn" });
            });
        `);
    });
    const state = await x.command({ type: "idle_check" });
    assert.equal(state.pendingInput, true);
    assert.equal(state.idle, false);
    const owner = new AbortController();
    await x.host.command({ type: "pause_input", id: "upgrade" }, x.tty.add, owner.signal);
    const upgrading = await x.command({ type: "idle_check" });
    assert.equal(upgrading.pendingInput, false);
    assert.equal(upgrading.idle, false);
    owner.abort();
    assert.equal((await x.command({ type: "idle_check" })).pendingInput, true);
});

test("a locked selector rename is contained inside the hosted selector", timeout, async (t) => {
    await hosted(t);
    const busy = Object.assign(new Error("Session write lease is held: other"), { code: "EBUSY" });
    const messages: string[] = [];
    const selector = {
        renameTargetPath: "/fixture/other.jsonl",
        renameSession: async () => { throw busy; },
        exitRenameMode() {},
        header: { setStatusMessage(message) { messages.push(message.message); } },
        requestRender() {},
    };
    await Reflect.get(pi.SessionSelectorComponent.prototype, "confirmRename").call(selector, "new name");
    assert.match(messages.join(" "), /Session write lease is held/);
});

test("an attached terminal negotiates image cell size at the next idle boundary", timeout, async (t) => {
    const x = await hosted(t);
    await x.f.command({ op: "reply", pause: "capability", text: "reply" });
    await x.deliver("active-terminal", "keep the current task active");
    await x.f.command({ op: "wait", pause: "capability" });
    const isCellQuery = (e: TerminalEvent) => e.type === "terminal_query" && e.data === "\x1b[16t";
    try {
        await x.command({ type: "attach", columns: 91, rows: 27,
            environment: { TERM: "xterm-kitty", TERM_PROGRAM: "kitty" } });
        assert.equal(x.tty.events.some(isCellQuery), false);
    } finally {
        await x.f.command({ op: "release", pause: "capability" });
    }
    await x.ended("active-terminal");
    await x.tty.find(isCellQuery);
});
