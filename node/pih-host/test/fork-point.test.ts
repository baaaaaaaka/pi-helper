import assert from "node:assert/strict";
import { test } from "node:test";
import { latestForkPoint } from "../src/fork-point.ts";
import { pi } from "./fixture.ts";

test("fork selects the requested run on the active branch after navigation", () => {
    const manager = pi.SessionManager.inMemory("/fixture");
    const answer = manager.appendCustomEntry("answer", {});
    const oldLeaf = manager.appendCustomEntry("pih.run", { runId: "first", outcome: "completed", entryId: answer });
    manager.resetLeaf();
    const sibling = manager.appendCustomEntry("answer", {});
    manager.appendCustomEntry("pih.run", { runId: "other", outcome: "completed", entryId: sibling });
    assert.equal(latestForkPoint(manager, "other"), sibling);

    manager.branch(oldLeaf);
    assert.equal(latestForkPoint(manager), answer);
    assert.equal(latestForkPoint(manager, "first"), answer);
    assert.equal(latestForkPoint(manager, "other"), null);
    manager.appendCustomEntry("pih.run", { runId: "invalid", outcome: "completed", entryId: sibling });
    assert.equal(latestForkPoint(manager, "invalid"), null);
    assert.equal(latestForkPoint(manager), answer);
});

test("fork sees a newer native final after a tracked run", () => {
    const manager = pi.SessionManager.inMemory("/fixture");
    const answer = manager.appendCustomEntry("answer", {});
    manager.appendCustomEntry("pih.run", { runId: "first", outcome: "completed", entryId: answer });
    manager.appendMessage({ role: "user", content: "native prompt", timestamp: 1 });
    const latest = manager.appendMessage({ role: "assistant", stopReason: "stop",
        content: [{ type: "text", text: "native answer" }], timestamp: 2 } as never);
    assert.equal(latestForkPoint(manager), latest);
    assert.equal(latestForkPoint(manager, "first"), answer);
});
