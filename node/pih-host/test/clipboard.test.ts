import assert from "node:assert/strict";
import { PassThrough } from "node:stream";
import { test } from "node:test";
import { routeClipboard } from "../src/clipboard.ts";
import { VirtualTerminal } from "../src/virtual-terminal.ts";

test("OSC 52 written to stdout reaches the attached terminal and nothing else is diverted", () => {
    const stdout = new PassThrough() as unknown as NodeJS.WriteStream;
    const logged: string[] = [];
    stdout.write = ((chunk: string) => { logged.push(String(chunk)); return true; }) as never;
    const terminal = new VirtualTerminal();
    const seen: string[] = [];
    terminal.attach((event) => { if (event.type === "terminal_output") seen.push(event.data); return true; }, 80, 24);
    routeClipboard(terminal, stdout);
    const copy = "\x1b]52;c;" + Buffer.from("copied text").toString("base64") + "\x07";
    stdout.write(copy);
    stdout.write("ordinary log line\n");
    assert.ok(seen.join("").includes(copy));
    assert.deepEqual(logged, ["ordinary log line\n"]);
});

test("a later host takes over the clipboard route of the same stream", () => {
    const stdout = new PassThrough() as unknown as NodeJS.WriteStream;
    stdout.write = (() => true) as never;
    const first = new VirtualTerminal();
    const second = new VirtualTerminal();
    const seen: string[] = [];
    second.attach((event) => { if (event.type === "terminal_output") seen.push(event.data); return true; }, 80, 24);
    routeClipboard(first, stdout);
    routeClipboard(second, stdout);
    stdout.write("\x1b]52;c;eA==\x07");
    assert.ok(seen.join("").includes("\x1b]52;c;eA==\x07"));
});
