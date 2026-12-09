import assert from "node:assert/strict";
import { test } from "node:test";
import { controlInteractiveMode, initialTuiMode } from "../src/pi-tui.ts";
import type { HostEvent } from "../src/protocol.ts";

test("missing fullscreen members allow regular mode and report the downgrade", () => {
    const events: HostEvent[] = [];
    const detach = () => assert.fail("terminal detached");
    const report = (event: HostEvent) => events.push(event);
    const missingSwitch = { ui: { requestRender() {} }, async shutdown() {} };
    assert.equal(initialTuiMode(missingSwitch), "regular");
    controlInteractiveMode(missingSwitch, detach, report)?.();

    const switched: string[] = [];
    const missingRedraw = {
        switchTuiMode(mode: string) { switched.push(mode); return true; },
        async shutdown() {},
    };
    assert.equal(controlInteractiveMode(missingRedraw, detach, report), undefined);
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
    controlInteractiveMode(mode, () => calls.push("detach"), () => {});
    await mode.shutdown();
    assert.ok(calls.includes("shutdown"), calls.join(","));
});
