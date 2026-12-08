import assert from "node:assert/strict";
import { mkdir, mkdtemp, rm } from "node:fs/promises";
import { createConnection } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { once } from "node:events";
import { test } from "node:test";
import { Frames, encodeFrame, parseRequest } from "../src/protocol.ts";
import { listen } from "../src/socket.ts";

test("socket authenticates and exchanges framed commands and events", async (t) => {
    const root = await mkdtemp(join(tmpdir(), "pih-wire-"));
    const dir = join(root, "run");
    await mkdir(dir, { mode: 0o700 });
    const path = join(dir, "s");
    const target = { id: "pi", path: "/isolated/session.jsonl" };
    const requests: unknown[] = [];
    const host = {
        target,
        terminal: { isAttached: () => false },
        async command(q) { requests.push(q); return { status: "queued" }; },
    };
    const server = await listen(path, "fixture-token", host as never);
    const client = createConnection(path);
    t.after(async () => {
        client.destroy();
        await server.close();
        await rm(root, { recursive: true, force: true });
    });
    await once(client, "connect");
    const messages: unknown[] = [];
    const frames = new Frames((value) => {
        messages.push(value);
        client.emit("host-frame");
    });
    client.on("data", (data) => frames.push(data));
    const hello = encodeFrame({ id: "auth", type: "hello", token: "fixture-token" });
    const request = { id: "1", type: "deliver", target, inputId: "turn-1", text: "probe" } as const;
    const gotResponse = once(client, "host-frame");
    client.write(hello.subarray(0, 2));
    client.write(Buffer.concat([hello.subarray(2), encodeFrame(request)]));
    await gotResponse;
    if (messages.length < 2) await once(client, "host-frame");
    assert.deepEqual(requests, [request]);
    assert.deepEqual(messages, [
        { type: "response", id: "auth", result: { target } },
        { type: "response", id: "1", result: { status: "queued" } },
    ]);
    const gotEvent = once(client, "host-frame");
    server.broadcast({ type: "run_start", target, runId: "turn-1" });
    await gotEvent;
    assert.deepEqual(messages[2], { type: "run_start", target, runId: "turn-1" });
});

test("socket parser rejects oversized frames and invalid dimensions", () => {
    const header = Buffer.alloc(4);
    header.writeUInt32BE(0xffffffff);
    const decoder = new Frames(() => assert.fail("oversized frame was delivered"));
    assert.throws(() => decoder.push(header), /Invalid host frame size/);
    assert.throws(() => parseRequest({ type: "attach", id: "1", rows: 0, columns: 10 }), /Invalid host request/);
    assert.deepEqual(parseRequest({ type: "idle_check", id: "idle" }), { type: "idle_check", id: "idle" });
    assert.throws(() => parseRequest({ type: "save_and_stop", id: "1", token: "" }), /Invalid host request/);
});
