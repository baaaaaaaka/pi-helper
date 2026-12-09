import assert from "node:assert/strict";
import { setImmediate } from "node:timers/promises";
import { test } from "node:test";
import { Submissions } from "../src/submission.ts";

const target = { path: "/fixture/session.jsonl", id: "session" };

function fixture(refresh = async () => {}, prepare = async () => {}) {
    const calls: Array<{ text: string; streamingBehavior?: string }> = [];
    const finished = Promise.withResolvers<void>();
    const handedOff: unknown[] = [];
    const nextTurn = { role: "custom", content: "next turn" };
    const emitters: Array<(event: any) => void> = [];
    let compacting = false;
    let streaming = false;
    const session = {
        sessionId: target.id,
        sessionManager: {},
        agent: { prompt(input) { handedOff.push(input); }, steer() {}, followUp() {}, peekQueuedMessages() { return []; } },
        _pendingNextTurnMessages: [nextTurn],
        get isIdle() { return !compacting && !streaming; },
        get isStreaming() { return streaming; },
        subscribe(listener) { emitters.push(listener); },
        async navigateTree() {
            compacting = true;
            await prepare();
            compacting = false;
        },
        async prompt(text, options) {
            calls.push({ text, streamingBehavior: options.streamingBehavior });
            if (streaming && !options.streamingBehavior) throw new Error("Agent is already processing");
            if (streaming) return options.preflightResult("queued");
            streaming = true;
            await prepare();
            const input = [{ role: "user", content: text }, ...session._pendingNextTurnMessages];
            session._pendingNextTurnMessages = [];
            options.preflightResult("started");
            await session.agent.prompt(input);
            await finished.promise;
        },
    };
    const submissions = new Submissions(() => "tui", () => 0, () => {});
    const wrapped = submissions.use(session as never, target, refresh);
    const deliver = () => submissions.deliver({ target, inputId: "teams", text: "model request" });
    return { calls, finished, submissions, deliver, wrapped, handedOff, nextTurn,
        emit(event: unknown) { for (const listener of emitters) listener(event); },
        async navigateTree() { await (wrapped as unknown as { navigateTree(): Promise<void> }).navigateTree(); },
        startCompaction() { compacting = true; },
        endCompaction() {
            compacting = false;
            for (const emit of emitters) emit({ type: "compaction_end", reason: "manual" });
        },
    };
}

test("an explicit cancel during Teams refresh prevents the native prompt", async () => {
    const refresh = Promise.withResolvers<void>();
    const entered = Promise.withResolvers<void>();
    const f = fixture(async () => { entered.resolve(); await refresh.promise; });
    f.deliver();
    await entered.promise;
    try {
        const cancelled = await f.submissions.cancel(target, "teams");
        assert.deepEqual(cancelled.queued, ["teams"]);
    } finally {
        refresh.resolve();
        f.finished.resolve();
    }
    await setImmediate();
    assert.deepEqual(f.calls, []);
});

test("manual compaction settlement schedules Teams input", async () => {
    const f = fixture();
    f.startCompaction();
    f.deliver();
    await setImmediate();
    assert.deepEqual(f.calls, []);
    f.endCompaction();
    await setImmediate();
    f.finished.resolve();
    assert.equal(f.calls[0]?.text, "model request");
});

test("a steer that expires before a turn boundary can be redelivered once", async () => {
    const f = fixture();
    const first = f.wrapped.prompt("initial");
    await setImmediate();
    f.emit({ type: "agent_start" });
    const input = { target, inputId: "steer", text: "requeued" };
    assert.equal(f.submissions.deliver({ ...input, expectedRun: "tui" }), "queued");
    f.finished.resolve();
    await first;
    f.emit({ type: "agent_settled", aborted: false });
    assert.equal(f.submissions.deliver(input), "queued");
    assert.equal(f.submissions.deliver(input), "already_admitted");
});

test("Teams input queued during tree navigation starts after it finishes", async () => {
    const summary = Promise.withResolvers<void>();
    const f = fixture(undefined, () => summary.promise);
    const navigation = f.navigateTree();
    assert.equal(f.deliver(), "queued");
    await setImmediate();
    assert.deepEqual(f.calls, []);
    summary.resolve();
    await navigation;
    await setImmediate();
    f.finished.resolve();
    assert.equal(f.calls[0]?.text, "model request");
});

test("a TUI prompt admitted after Teams starts uses Pi steering", async () => {
    const refresh = Promise.withResolvers<void>();
    const entered = Promise.withResolvers<void>();
    const f = fixture(async () => { entered.resolve(); await refresh.promise; });
    f.deliver();
    await entered.promise;
    const tui = f.wrapped.prompt("terminal request");
    refresh.resolve();
    try {
        await tui;
        assert.deepEqual(f.calls[1], { text: "terminal request", streamingBehavior: "steer" });
    } finally {
        f.finished.resolve();
    }
});

test("an explicit cancel during native preflight preserves the extension's next-turn message", async () => {
    const prepare = Promise.withResolvers<void>();
    const entered = Promise.withResolvers<void>();
    const f = fixture(undefined, async () => { entered.resolve(); await prepare.promise; });
    f.deliver();
    await entered.promise;
    try {
        assert.deepEqual((await f.submissions.cancel(target, "teams")).queued, ["teams"]);
    } finally {
        prepare.resolve();
        f.finished.resolve();
    }
    await setImmediate();
    assert.deepEqual(f.handedOff, []);
    assert.deepEqual(Reflect.get(f.wrapped, "_pendingNextTurnMessages"), [f.nextTurn]);
});
