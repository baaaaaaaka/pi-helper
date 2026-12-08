import assert from "node:assert/strict";
import { mkdir, mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { types } from "node:util";
import { VirtualTerminal } from "../src/virtual-terminal.ts";
import { pi, runtime } from "./fixture.ts";

function method(owner: object, name: string, supplied: number) {
    const fn = Reflect.get(owner, name);
    assert.ok(typeof fn === "function", name + " must be callable");
    assert.ok(fn.length <= supplied, name + " requires more arguments than the adapter supplies");
    return fn;
}

test("Pi 1.8 adapter members have compatible signatures", async (t) => {
    const cwd = await mkdtemp(join(tmpdir(), "m09-compat-"));
    t.after(() => rm(cwd, { recursive: true, force: true }));
    const agentDir = join(cwd, "agent");
    await mkdir(agentDir);
    process.env.PI_CODING_AGENT_DIR = agentDir;
    const r = await runtime({ cwd, agentDir, path: join(cwd, "probe.jsonl") });
    try {
        pi.initTheme(undefined, false);
        await t.test("fullscreen pin, force-render and shutdown", (t) => {
            const mode = new pi.InteractiveMode(r, { terminal: new VirtualTerminal(), tuiMode: "fullscreen" });
            t.after(() => mode.stop("clear"));
            const proto = pi.InteractiveMode.prototype;
            const switchMode = method(proto, "switchTuiMode", 1);
            assert.equal(typeof switchMode.call(mode, "fullscreen"), "boolean");
            const ui = Reflect.get(mode, "ui");
            assert.ok(ui && typeof ui === "object", "InteractiveMode.ui must exist");
            assert.equal(method(ui, "requestRender", 1).call(ui, true), undefined);
            assert.ok(types.isAsyncFunction(method(proto, "shutdown", 1)), "shutdown must be async");
        });
        await t.test("managed continuation and run state", async () => {
            const session = r.session;
            assert.ok(session.agent && typeof session.agent === "object", "AgentSession.agent must exist");
            assert.equal(typeof method(session.agent, "hasQueuedMessages", 0).call(session.agent), "boolean");
            assert.ok(types.isAsyncFunction(method(session.agent, "continue", 0)), "Agent.continue must be async");
            for (const name of ["_agentRunAbortRequested", "_isAgentRunActive"]) {
                assert.equal(typeof Reflect.get(session, name), "boolean", name);
                assert.ok(Reflect.set(session, name, Reflect.get(session, name)), name + " must be writable");
            }
            const postRun = method(session, "_handlePostAgentRun", 0).call(session);
            assert.ok(postRun instanceof Promise, "_handlePostAgentRun must return a promise");
            assert.equal(typeof (await postRun), "boolean");
            const settled = method(session, "_emitAgentSettled", 0).call(session);
            assert.ok(settled instanceof Promise, "_emitAgentSettled must return a promise");
            assert.equal(await settled, undefined);
        });
        await t.test("reclaim can inspect pending input and restore an unpublished leaf", (t) => {
            const mode = new pi.InteractiveMode(r, { terminal: new VirtualTerminal(), tuiMode: "fullscreen" });
            t.after(() => mode.stop("clear"));
            const editor = Reflect.get(mode, "editor");
            method(editor, "setText", 1).call(editor, "probe draft");
            assert.equal(method(editor, "getText", 0).call(editor), "probe draft");
            assert.ok(Array.isArray(Reflect.get(mode, "pendingUserInputs")));
            assert.ok(Array.isArray(Reflect.get(r.session, "_pendingCustomMessages")));
            assert.ok(Reflect.has(r.session.extensionRunner, "activeUIPrompt"));
            const manager = pi.SessionManager.inMemory(cwd);
            const load = Reflect.get(manager, "_loadEntries");
            assert.equal(typeof load, "function");
            const header = { ...manager.getHeader(), id: "probe-session" };
            load.call(manager, [header]);
            assert.equal(manager.getSessionId(), header.id);
        });
    } finally {
        await r.dispose();
    }
});
