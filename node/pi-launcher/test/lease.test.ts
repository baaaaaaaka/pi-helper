import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdir, readFile, readdir, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { createSessionLeases, sessionLeaseKey } from "../../pih-control/src/session-lease.ts";
import { DEADLINE } from "../../pih-host/test/fixture.ts";
import { capture, fixture, held, rpc, start, transcript } from "./fixture.ts";

async function bytes(path: string) {
    try {
        return await readFile(path, "utf8");
    } catch (error) {
        if (error.code !== "ENOENT") throw error;
        return undefined;
    }
}

for (const shape of ["missing", "empty", "no newline", "legacy"]) {
    test("P1-3 locked " + shape + " session has zero writes", { timeout: DEADLINE }, async (t) => {
        const f = await fixture(t);
        await mkdir(dirname(f.path), { recursive: true });
        const id = randomUUID();
        const data = shape === "missing" ? undefined : shape === "empty" ? "" :
            shape === "legacy" ? transcript(f.cwd, id, 1) : transcript(f.cwd, id).trimEnd();
        if (data !== undefined) await writeFile(f.path, data);
        const lease = data ? held(f, "id", sessionLeaseKey(f.path, id)) : held(f, "path", f.path);
        f.cleanup(async () => lease.release());
        const first = await capture(start(f, ["--mode", "json", "--session", f.path, "--name", "blocked"]));
        assert.equal(first.code, 1, first.stderr);
        assert.match(first.stderr, /Session write lease is held/);
        assert.equal(first.stdout, "");
        assert.equal(await bytes(f.path), data);
    });
}

for (const shape of ["missing", "empty"]) {
    test("P1-3 competing launchers keep the first user in a " + shape + " target", { timeout: DEADLINE }, async (t) => {
        const f = await fixture(t);
        if (shape === "empty") {
            await mkdir(dirname(f.path), { recursive: true });
            await writeFile(f.path, "");
        }
        const first = rpc(f, ["--no-extensions", "--session", f.path]);
        const state = await first.send("get_state");
        assert.equal(state.data.sessionFile, f.path);
        const before = await bytes(f.path);
        const second = await capture(start(f, ["-p", "--session", f.path, "lose"]));
        assert.equal(second.code, 1, second.stderr);
        assert.match(second.stderr, /Session write lease is held/);
        assert.equal(await bytes(f.path), before);
        await f.command({ op: "reply", text: "fake response" });
        assert.equal((await first.send("prompt", { message: "win" })).success, true);
        await first.read((event) => event.type === "agent_end");
        first.child.stdin.end();
        assert.equal((await first.decision)[0], 0);
        const result = await bytes(f.path);
        const entries = result!.trimEnd().split("\n").map((line) => JSON.parse(line));
        assert.equal(entries.filter((entry) => entry.type === "session").length, 1);
        assert.equal(entries.find((entry) => entry.message?.role === "user").message.content[0].text, "win");
        assert.ok(!entries.some((entry) => entry.customType === "pih.bridge"));
    });
}

test("P1-16 RPC switch is guarded without user extensions and a failed resume keeps the old lock",
    { timeout: DEADLINE }, async (t) => {
        const f = await fixture(t);
        await mkdir(dirname(f.path), { recursive: true });
        const id = randomUUID();
        const blocked = join(dirname(f.path), "blocked.jsonl");
        const data = transcript(f.cwd, id).trimEnd();
        await writeFile(blocked, data);
        const lease = held(f, "id", sessionLeaseKey(blocked, id));
        f.cleanup(async () => lease.release());
        const first = rpc(f, ["--no-extensions", "--session", f.path]);
        assert.equal((await first.send("get_state")).data.sessionFile, f.path);
        const result = await first.send("switch_session", { sessionPath: blocked });
        assert.deepEqual(result.data, { cancelled: true });
        assert.equal(await bytes(blocked), data);
        const badCwd = join(dirname(f.path), "missing-cwd.jsonl");
        await writeFile(badCwd, transcript(join(f.root, "missing-cwd"), randomUUID()));
        assert.equal((await first.send("switch_session", { sessionPath: badCwd })).success, false);
        const second = await capture(start(f, ["-p", "--session", f.path, "lose"]));
        assert.equal(second.code, 1);
        assert.match(second.stderr, /Session write lease is held/);
        const free = join(dirname(f.path), "free.jsonl");
        await writeFile(free, transcript(f.cwd, randomUUID()));
        assert.deepEqual((await first.send("switch_session", { sessionPath: free })).data, { cancelled: false });
        await assertReleased(f.path);
        assert.equal((await first.send("get_state")).data.sessionFile, free);
    });

async function assertReleased(path: string) {
    const options = { ...processIdentity("launcher-test", process.pid), nonce: randomUUID, now: () => 1 };
    const locker = createSessionLeases(dirname(path), options);
    const lease = locker.acquire("path", path);
    lease.release();
}

test("P1-16 CLI and RPC forks publish a locked child and preserve source history", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await mkdir(dirname(f.path), { recursive: true });
    const source = transcript(f.cwd, randomUUID());
    await writeFile(f.path, source);
    const child = rpc(f, ["--session-dir", dirname(f.path), "--fork", f.path, "--name", "forked"]);
    const state = (await child.send("get_state")).data;
    assert.notEqual(state.sessionFile, f.path);
    assert.equal(JSON.parse((await bytes(state.sessionFile))!.split("\n")[0]).parentSession, f.path);
    const blocked = await capture(start(f, ["-p", "--session", state.sessionFile, "cannot write"]));
    assert.equal(blocked.code, 1, blocked.stderr);
    assert.match(blocked.stderr, /Session write lease is held/);
    assert.deepEqual((await child.send("clone")).data, { cancelled: false });
    const cloned = (await child.send("get_state")).data.sessionFile;
    assert.notEqual(cloned, state.sessionFile);
    const files = (await readdir(dirname(f.path))).filter((file) => file.endsWith(".jsonl"));
    assert.equal(files.length, 3);
    assert.equal(await bytes(f.path), source);
    const blockedClone = await capture(start(f, ["-p", "--session", cloned, "cannot write"]));
    assert.match(blockedClone.stderr, /Session write lease is held/);
});

test("an explicit session path contends with a launcher using a custom root", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const custom = join(f.root, "custom");
    const nested = join(custom, "nested");
    const path = join(nested, "session.jsonl");
    await mkdir(nested, { recursive: true });
    const source = transcript(f.cwd, randomUUID());
    await writeFile(path, source);
    const first = rpc(f, ["--session-dir", custom, "--session", path]);
    assert.equal((await first.send("get_state")).data.sessionFile, path);
    const before = await bytes(path);
    const second = await capture(start(f, ["--session", path, "--mode", "json", "--name", "unexpected"]));
    assert.equal(second.code, 1);
    assert.match(second.stderr, /Session write lease is held/);
    assert.equal(await bytes(path), before);
});
