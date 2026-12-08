import assert from "node:assert/strict";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { DEADLINE, fixture, native, pi, runtime } from "./fixture.ts";

function trackMessages(messages) {
    return (manager) => new Proxy(manager, {
        get(target, property, receiver) {
            if (property !== "appendMessage") return Reflect.get(target, property, receiver);
            return (message) => {
                const id = target.appendMessage(message);
                messages.set(message, id);
                return id;
            };
        },
    });
}

test("P1-1 SDK and native use the same model, tools, extensions, context and thinking", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await writeFile(join(f.cwd, "AGENTS.md"), "P1_PROJECT_CONTEXT");
    await writeFile(join(f.cwd, ".pi", "extensions", "rewrite.ts"),
        'export default pi => pi.on("input", () => ({action:"transform", text:"P1_EXTENSION"}));');
    await f.command({ op: "reply", text: "first" });
    await native(f, "--approve", "-p", "--session", f.path, "probe");
    const first = await f.command({ op: "request", seq: 1 });
    const r = await runtime(f);
    f.cleanup(() => r.dispose());
    await r.session.bindExtensions({});
    await f.command({ op: "reply", text: "second" });
    await r.session.prompt("probe");
    const second = await f.command({ op: "request", seq: 2 });
    assert.ok(JSON.stringify(first.messages).includes("P1_PROJECT_CONTEXT"));
    assert.ok(JSON.stringify(first.messages).includes("P1_EXTENSION"));
    assert.equal(first.model, second.model);
    assert.equal(first.reasoning_effort, second.reasoning_effort);
    assert.deepEqual(first.tools, second.tools);
    assert.deepEqual(first.messages[0], second.messages[0]);
    assert.deepEqual(first.messages.at(-1), second.messages.at(-1));
});

test("P1-2 InteractiveMode fullscreen has an injectable terminal and a public full-render operation", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const r = await runtime(f);
    f.cleanup(() => r.dispose());
    const output: string[] = [];
    const write = (data: string) => { output.push(data); };
    let input;
    const terminal = {
        columns: 80, rows: 24, kittyProtocolActive: false,
        start(onInput) { input = onInput; },
        stop() {}, drainInput: async () => {}, write,
        moveBy() {}, hideCursor() {}, showCursor() {},
        clearLine() {}, clearFromCursor() {}, clearScreen() {},
        setTitle() {}, setProgress() {}, setProgramStatus() {},
    };
    pi.initTheme(undefined, false);
    const mode = new pi.InteractiveMode(r, { terminal, tuiMode: "fullscreen" });
    f.cleanup(async () => mode.stop("clear"));
    await mode.init();
    assert.equal(typeof input, "function");
    assert.ok(output.join("").includes("\x1b[?1049h"));
    await t.test("public force-render method", { todo: "Pi 1.8 exposes force-render only through the internal UI" }, () => {
        assert.equal(typeof mode.requestRender, "function");
    });
});

test("P1-4 turn boundary passes the injected object through to SessionManager", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const captured = new Map();
    const r = await runtime(f, trackMessages(captured));
    f.cleanup(() => r.dispose());
    const injected = { role: "user", content: [{ type: "text", text: "boundary" }], timestamp: 1 };
    const original = r.session.agent.prepareNextTurnWithContext;
    let inject = false;
    r.session.agent.prepareNextTurnWithContext = async (turn, signal) => {
        const next = await original(turn, signal);
        if (!inject) return next;
        inject = false;
        return { ...next, messages: [...(next.messages ?? []), injected] };
    };
    await f.command({ op: "reply", pause: "first", tool: "read", arguments: '{"path":"AGENTS.md"}' });
    await f.command({ op: "reply", text: "done" });
    const run = r.session.prompt("start");
    await f.command({ op: "wait", pause: "first" });
    inject = true;
    await f.command({ op: "release", pause: "first" });
    await run;
    const second = await f.command({ op: "request", seq: 2 });
    assert.ok(JSON.stringify(second.messages).includes("boundary"));
    assert.equal(typeof captured.get(injected), "string", "message identity must survive persistence");
});

test("P1-5 abort preserves the native follow-up queue and its image", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const r = await runtime(f);
    f.cleanup(() => r.dispose());
    await f.command({ op: "reply", pause: "first" });
    const run = r.session.prompt("running");
    await f.command({ op: "wait", pause: "first" });
    const image = { type: "image", mimeType: "image/png",
        data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Y9ZKngAAAAASUVORK5CYII=" };
    assert.equal(await r.session.followUp("follow", [image]), "queued");
    await r.session.abort();
    await run;
    assert.deepEqual(r.session.getFollowUpMessages(), ["follow"]);
    assert.deepEqual(r.session.agent.peekQueuedMessages()[0].content[1], image);
});

test("P1-6 settled fires once after a tool round and keeps custom entries out of context", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const assistant = new Map();
    const r = await runtime(f, trackMessages(assistant));
    f.cleanup(() => r.dispose());
    const marker = "P1_RUN_MARKER";
    const ends: string[] = [];
    r.session.subscribe((event) => {
        if (event.type !== "agent_settled") return;
        const messages = [...assistant.entries()].filter(([m]) => m.role === "assistant");
        ends.push(messages.at(-1)?.[1]);
        r.session.sessionManager.appendCustomEntry("pih.run", { marker });
    });
    await f.command({ op: "reply", tool: "read", arguments: '{"path":"AGENTS.md"}' });
    await f.command({ op: "reply", text: "tool final" });
    await f.command({ op: "reply", text: "next final" });
    await r.session.prompt("tool");
    await r.session.prompt("next");
    const third = await f.command({ op: "request", seq: 3 });
    assert.equal(ends.length, 2);
    assert.ok(ends.every(Boolean));
    assert.notEqual(ends[0], ends[1]);
    assert.ok(!JSON.stringify(third).includes(marker));
});

test("P1-16 a normal public SessionManager open can repair a session before runtime creation", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await f.command({ op: "reply", text: "write" });
    const r = await runtime(f);
    f.cleanup(() => r.dispose());
    await r.session.prompt("persist");
    const file = await readFile(f.path);
    assert.equal(file.at(-1), 10);
    const missingNewline = file.subarray(0, -1);
    await mkdir(dirname(f.path), { recursive: true });
    await writeFile(f.path, missingNewline);
    pi.SessionManager.open(f.path);
    await t.test("plain open leaves repair to the runtime guard", { todo: "Pi 1.8 repairs the file during open" }, async () => {
        assert.ok((await readFile(f.path)).equals(missingNewline));
    });
});
