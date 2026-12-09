import assert from "node:assert/strict";
import { test } from "node:test";
import { VirtualTerminal } from "../src/virtual-terminal.ts";

test("P1-2 query ownership stays fixed across attach, split replies and replacement", async () => {
    const terminal = new VirtualTerminal();
    const responses: string[] = [];
    const first: Array<{ type: string; data?: string; queryId?: number }> = [];
    const second: Array<{ type: string; data?: string; queryId?: number }> = [];
    const oldClient = (event) => (first.push(event), true);
    const newClient = (event) => (second.push(event), true);
    terminal.start((data) => responses.push(data), () => {});
    terminal.write("\x1b[");
    terminal.write("c");
    terminal.attach(oldClient, 90, 25);
    await new Promise<void>((resolve) => queueMicrotask(resolve));
    assert.deepEqual(responses, ["\x1b[?1;2c"]);
    assert.equal(first.filter((e) => e.type === "terminal_query" && e.data === "\x1b[c").length, 1);

    terminal.write("\x1b]11;?");
    terminal.write("\x07");
    const query = first.find((e) => e.type === "terminal_query" && e.data === "\x1b]11;?\x07");
    assert.ok(query?.queryId);
    terminal.reply(oldClient, query.queryId, "\x1b]11;rgb:00/");
    terminal.reply(oldClient, query.queryId, "00/00\x07");
    terminal.reply(oldClient, query.queryId, "\x1b]11;rgb:ff/ff/ff\x07");
    assert.deepEqual(responses, ["\x1b[?1;2c", "\x1b]11;rgb:00/00/00\x07"]);

    terminal.write("\x1b[c");
    const late = first.filter((e) => e.type === "terminal_query").at(-1)!;
    terminal.attach(newClient, 90, 25);
    terminal.reply(oldClient, late.queryId!, "\x1b[?1;2c");
    terminal.reply(newClient, late.queryId!, "\x1b[?1;2c");
    assert.equal(responses.length, 2);
    assert.ok(first.some((e) => e.type === "terminal_closed"));
});

test("xterm modifyOtherKeys Ctrl+Z suspends only the client", () => {
    const terminal = new VirtualTerminal();
    const events: Array<{ type: string; reason?: string }> = [];
    const client = (event) => (events.push(event), true);
    terminal.start(() => assert.fail("suspend reached Pi"), () => {});
    terminal.attach(client, 90, 25);
    terminal.receive(client, "\x1b[27;5;122~");
    assert.deepEqual(events.at(-1), { type: "terminal_closed", reason: "suspend" });
});

test("keyboard negotiation and cleanup are local to each attachment", () => {
    const terminal = new VirtualTerminal();
    const events: Array<{ type: string; data?: string; queryId?: number }> = [];
    const client = (event) => (events.push(event), true);
    terminal.start((data) => assert.fail("negotiation leaked to Pi: " + data), () => {});
    terminal.attach(client, 90, 25);
    const kitty = events.find((e) => e.type === "terminal_query" && e.data === "\x1b[?u");
    const attributes = events.find((e) => e.type === "terminal_query" && e.data === "\x1b[c");
    assert.ok(kitty?.queryId && attributes?.queryId);
    terminal.reply(client, kitty.queryId, "\x1b[?7u");
    assert.equal(terminal.kittyProtocolActive, true);
    terminal.detach("detach");
    assert.equal(terminal.kittyProtocolActive, false);
    assert.match(events.at(-2)?.data ?? "", /\x1b\[<u/);

    events.length = 0;
    terminal.attach(client, 90, 25);
    const fallback = events.find((e) => e.type === "terminal_query" && e.data === "\x1b[c");
    assert.ok(fallback?.queryId);
    terminal.reply(client, fallback.queryId, "\x1b[?1;2c");
    assert.equal(terminal.kittyProtocolActive, false);
    assert.match(events.at(-1)?.data ?? "", /\x1b\[>4;2m/);
    terminal.detach("detach");
    assert.match(events.at(-2)?.data ?? "", /\x1b\[>4;0m/);
});
