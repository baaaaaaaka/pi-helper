import assert from "node:assert/strict";
import { test } from "node:test";
import { InputPausedError } from "../../pih-control/src/submission.ts";
import { controlInteractiveMode, initialTuiMode, interactiveInput } from "../src/pi-tui.ts";
import type { HostEvent } from "../src/protocol.ts";

test("missing fullscreen members allow regular mode and report the downgrade", () => {
    const events: HostEvent[] = [];
    const detach = () => assert.fail("terminal detached");
    const report = (event: HostEvent) => events.push(event);
    const missingSwitch = { ui: { requestRender() {} }, async shutdown() {} };
    assert.equal(initialTuiMode(missingSwitch), "regular");
    controlInteractiveMode(missingSwitch, detach, report, detach)?.();

    const switched: string[] = [];
    const missingRedraw = {
        switchTuiMode(mode: string) { switched.push(mode); return true; },
        async shutdown() {},
    };
    assert.equal(controlInteractiveMode(missingRedraw, detach, report, detach), undefined);
    assert.equal(missingRedraw.switchTuiMode("regular"), true);
    assert.deepEqual(switched, ["regular"]);
    assert.deepEqual(events, [
        { type: "fault", message: "fullscreen-pin unavailable" },
        { type: "fault", message: "fullscreen-pin unavailable" },
    ]);
});

test("interactive quit invokes native shutdown", async () => {
    const calls: string[] = [];
    const mode = {
        ui: { requestRender() {} },
        switchTuiMode() { return true; },
        async shutdown() { calls.push("shutdown"); },
    };
    controlInteractiveMode(mode, () => calls.push("detach"), () => {}, () => {});
    await mode.shutdown();
    assert.ok(calls.includes("shutdown"), calls.join(","));
});

test("a refused editor submission keeps the draft and handles the asynchronous error", async () => {
    const errors: string[] = [];
    let draft = "";
    const mode = {
        editor: { getText: () => draft, setText: (text: string) => { draft = text; } },
        defaultEditor: { onSubmit: async (_text: string) => { throw new InputPausedError("Pi input is paused for an upgrade"); } },
        pendingUserInputs: [],
        showError: (message: string) => errors.push(message),
    };
    interactiveInput(mode, async (action) => await action());
    await mode.defaultEditor.onSubmit("keep this");
    assert.equal(draft, "keep this");
    assert.deepEqual(errors, ["Pi input is paused for an upgrade"]);
});

test("retained compaction input is pending even after Pi is idle", () => {
    const mode = {
        defaultEditor: { onSubmit() {} },
        pendingUserInputs: [],
        compactionQueuedMessages: [{ text: "retry", mode: "steer" }],
    };
    assert.equal(interactiveInput(mode, async (action) => await action()).pending(), true);
});

test("the configured Pi suspend action suspends only the client", () => {
    const calls: string[] = [];
    const mode = {
        ui: { requestRender() {} },
        switchTuiMode() { return true; },
        async shutdown() {},
        handleCtrlZ() { assert.fail("native suspend reached"); },
    };
    controlInteractiveMode(mode, () => {}, () => {}, () => calls.push("suspend"));
    mode.handleCtrlZ();
    assert.deepEqual(calls, ["suspend"]);
});
