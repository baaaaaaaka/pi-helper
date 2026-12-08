import assert from "node:assert/strict";
import { test } from "node:test";
import { continueQueue } from "../src/pi-input.ts";
import type { HostEvent } from "../../pih-host/src/protocol.ts";

test("missing continuation members leave queued messages for the next input", async () => {
    const events: HostEvent[] = [];
    const queued = [{ role: "user", content: "keep me" }];
    const original = queued[0];
    const session = {
        agent: {
            hasQueuedMessages: () => queued.length !== 0,
            async continue() { queued.shift(); },
        },
        _agentRunAbortRequested: true,
        _isAgentRunActive: false,
        async _emitAgentSettled() {},
    };
    await continueQueue(session, (event) => events.push(event));
    assert.equal(queued.length, 1);
    assert.equal(queued[0], original);
    assert.equal(session._agentRunAbortRequested, true);
    assert.equal(session._isAgentRunActive, false);
    assert.deepEqual(events, [{ type: "fault", message: "continuation unavailable" }]);
});
