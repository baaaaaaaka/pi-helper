import assert from "node:assert/strict";
import { test } from "node:test";
import { selectCancel } from "../src/cancel.ts";

test("cxp TestCancelCommands selectors, IDs, pending prompts and refusal text", () => {
    const running = { inputId: "turn-1", text: "Running job" };
    const first = { inputId: "turn-2", text: "Queued job 1" };
    const second = { inputId: "turn-3", text: "Queued job 2" };
    const third = { inputId: "turn-4", text: "Queued job 3" };
    assert.deepEqual(selectCancel("last", [first, second, third], running), {
        queued: ["turn-4"],
        reply: "turn canceled: `turn-4`\n\n**Canceled prompt:**\nQueued job 3\n\n**Still queued:**\n1. Queued job 1\n2. Queued job 2",
    });
    assert.deepEqual(selectCancel("turn-3", [first, second], running).queued, ["turn-3"]);
    assert.deepEqual(selectCancel("queued", [first], running).queued, ["turn-2"]);
    assert.equal(selectCancel("turn-999999", [], running).reply, "turn not found in this session: turn-999999");
    assert.equal(selectCancel("queued", [], running).reply, "no queued turn is available to cancel in this session.");
    assert.match(selectCancel("all", [], running).reply, /Running requests cancel requested:\*\*\n1. Running job/);
    assert.match(selectCancel("", []).reply, /^Nothing to cancel: no request is running or queued\.\n\nusage:/);
});
