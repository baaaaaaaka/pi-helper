import assert from "node:assert/strict";
import { fork } from "node:child_process";
import { once } from "node:events";
import { readFile } from "node:fs/promises";
import { dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { randomUUID } from "node:crypto";
import { test } from "node:test";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { createHost } from "../src/host.ts";
import { DEADLINE, fixture } from "./fixture.ts";
import { piEntry } from "./paths.ts";

test("P1-4 and P1-6 first prompt survives host death before run settlement", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const worker = fork(fileURLToPath(new URL("./crash-worker.ts", import.meta.url)), [f.cwd, f.agentDir, f.path]);
    const exit = once(worker, "exit");
    f.cleanup(async () => {
        if (worker.exitCode === null && worker.signalCode === null) worker.kill("SIGKILL");
        await exit;
    });
    const ready = once(worker, "message");
    await f.command({ op: "reply", pause: "first" });
    assert.equal((await ready)[0].type, "ready");
    worker.send("start");
    await f.command({ op: "wait", pause: "first" });
    worker.kill("SIGKILL");
    assert.equal((await exit)[1], "SIGKILL");
    const body = await readFile(f.path, "utf8");
    assert.ok(body.endsWith("\n"));
    const entries = body.trimEnd().split("\n").map((line) => JSON.parse(line));
    assert.equal(entries.filter((entry) => entry.type === "session").length, 1);
    const input = entries.find((entry) => entry.customType === "pih.input")?.data;
    assert.equal(input?.inputId, "turn-100");
    assert.equal(entries.find((entry) => entry.id === input?.entryId)?.message.content[0].text, "before crash");
    assert.equal(entries.some((entry) => entry.customType === "pih.run"), false);
    const host = await createHost({
        ...processIdentity("pih-test", process.pid), now: Date.now, nonce: randomUUID,
        piEntry, cwd: f.cwd, agentDir: f.agentDir,
        sessionRoot: dirname(f.path), sessionFile: f.path, report() {},
    });
    f.cleanup(() => host.close());
    assert.equal(host.target.id, entries[0].id);
    assert.equal(await readFile(f.path, "utf8"), body);
});
