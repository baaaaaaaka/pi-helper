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
    assert.equal(first.some((e) => e.type === "terminal_query"), false);

    terminal.write("\x1b]11;?");
    terminal.write("\x07");
    const query = first.find((e) => e.type === "terminal_query");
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
