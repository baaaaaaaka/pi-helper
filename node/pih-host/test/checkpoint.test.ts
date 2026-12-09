import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { restoreCheckpoint, saveCheckpoint } from "../src/checkpoint.ts";
import { pi } from "./fixture.ts";

test("an idle draft before the first turn is discoverable as a Pi session", async (t) => {
    const root = await mkdtemp(join(tmpdir(), "pih-draft-"));
    t.after(() => rm(root, { recursive: true }));
    const path = join(root, "sessions", "draft.jsonl");
    const manager = pi.SessionManager.open(path, undefined, root);
    const leaf = manager.appendCustomEntry("probe.data", {});
    await assert.rejects(readFile(path), { code: "ENOENT" });
    saveCheckpoint(root, path, manager, "draft", "nonce");
    const first = JSON.parse((await readFile(path, "utf8")).split("\n")[0]);
    assert.equal(first.id, manager.getSessionId());
    assert.equal(first.cwd, root);
    const reopened = pi.SessionManager.open(path);
    assert.equal(restoreCheckpoint(root, reopened)?.draft, "draft");
    assert.equal(reopened.getLeafId(), leaf);
});

test("a checkpoint can select an old branch only before external appends", async (t) => {
    const root = await mkdtemp(join(tmpdir(), "pih-leaf-"));
    t.after(() => rm(root, { recursive: true }));
    const path = join(root, "session.jsonl");
    const manager = pi.SessionManager.open(path, undefined, root);
    const first = manager.appendMessage({ role: "user", content: [{ type: "text", text: "first" }], timestamp: 1 });
    manager.appendMessage({ role: "assistant", content: [{ type: "text", text: "answer" }], timestamp: 2 });
    manager.branch(first);
    saveCheckpoint(root, path, manager, "draft", "nonce");
    assert.ok(await readFile(path, "utf8"));
    const unchanged = pi.SessionManager.open(path);
    assert.equal(restoreCheckpoint(root, unchanged)?.draft, "draft");
    assert.equal(unchanged.getLeafId(), first);
    const native = pi.SessionManager.open(path);
    const newest = native.appendMessage({ role: "user", content: [{ type: "text", text: "new turn" }], timestamp: 3 });
    const reopened = pi.SessionManager.open(path);
    assert.equal(restoreCheckpoint(root, reopened)?.draft, "draft");
    assert.equal(reopened.getLeafId(), newest);
});
