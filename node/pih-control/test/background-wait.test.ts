import assert from "node:assert/strict";
import { setImmediate } from "node:timers/promises";
import { test } from "node:test";
import { Submissions } from "../src/submission.ts";
import type { Background } from "../../pih-host/src/background.ts";

const target = { path: "/fixture/session.jsonl", id: "session" };

// A Pi session driven by hand: tests emit agent events and append the assistant answer.
function fixture(live: number[]) {
    const events: any[] = [];
    const listeners: Array<(event: any) => void> = [];
    let idle = true;
    const manager = { appendMessage: () => "entry-" + events.length, appendCustomEntry() {} };
    const session = {
        sessionId: target.id, sessionManager: manager,
        agent: { prompt() {}, steer() {}, followUp() {}, peekQueuedMessages() { return []; } },
        get isIdle() { return idle; },
        subscribe(listener: (event: any) => void) { listeners.push(listener); },
        async prompt() {},
        async abort() {},
    };
    const submissions = new Submissions(() => "id-" + events.length, () => 0, (event) => events.push(event));
    const wrapped = submissions.wrapManager(manager as never, target);
    submissions.use(session as never, target, async () => {});
    let changed = () => {};
    const stopped: string[] = [];
    const background: Background = {
        present: true,
        pending: async () => live.shift() ?? 0,
        stop: async () => { stopped.push("stop"); },
        onChange: (callback) => { changed = callback; return () => {}; },
    };
    submissions.watchBackground(background);
    const emit = (event: unknown) => { for (const listener of listeners) listener(event); };
    return {
        events, stopped, submissions,
        turn(text: string) {
            idle = false;
            emit({ type: "agent_start" });
            wrapped.appendMessage({ role: "assistant", content: [{ type: "text", text }], stopReason: "stop" } as never);
            idle = true;
            emit({ type: "agent_settled", aborted: false });
        },
        changed: () => changed(),
        kinds: () => events.map((event) => event.type),
    };
}

test("a run with live background work reports progress and stays open until the work ends", async () => {
    const f = fixture([2, 0, 0]);
    f.turn("I started two subagents.");
    await setImmediate();
    assert.deepEqual(f.kinds(), ["run_start", "run_progress"]);
    assert.equal(f.events[1].text, "I started two subagents.");
    f.turn("Both subagents finished: final answer.");
    await setImmediate();
    assert.deepEqual(f.kinds(), ["run_start", "run_progress", "run_end"]);
    assert.equal(f.events[2].outcome, "completed");
    assert.equal(f.events[0].runId, f.events[2].runId);
});

test("background work that ends without waking Pi ends the waiting run", async () => {
    const f = fixture([1, 0]);
    f.turn("Waiting for a subagent.");
    await setImmediate();
    assert.deepEqual(f.kinds(), ["run_start", "run_progress"]);
    f.changed();
    await setImmediate();
    assert.deepEqual(f.kinds(), ["run_start", "run_progress", "run_end"]);
});

test("cancelling a waiting run stops the background work and aborts the run", async () => {
    const f = fixture([1]);
    f.turn("Waiting for a subagent.");
    await setImmediate();
    const runId = f.events[0].runId;
    const result = await f.submissions.cancel(target, runId);
    assert.equal(result.running, runId);
    assert.deepEqual(f.stopped, ["stop"]);
    assert.equal(f.events.at(-1).type, "run_end");
    assert.equal(f.events.at(-1).outcome, "aborted");
});

test("a run without background work ends at once", async () => {
    const f = fixture([0]);
    f.turn("Done.");
    await setImmediate();
    assert.deepEqual(f.kinds(), ["run_start", "run_end"]);
});

test("a background extension that is not present never holds the end of a run", async () => {
    const f = fixture([5]);
    (f.submissions as unknown as { background: { present: boolean } }).background.present = false;
    f.turn("Done.");
    assert.deepEqual(f.kinds(), ["run_start", "run_end"]);
});
