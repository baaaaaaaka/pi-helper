import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { access, mkdir, readFile, utimes, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { createInterface } from "node:readline";
import { test } from "node:test";
import { DEADLINE } from "../../pih-host/test/fixture.ts";
import { piCli } from "../../pih-host/test/paths.ts";
import { capture, fixture, rpc, start, transcript } from "./fixture.ts";

function fault(mode: string, file: string) {
    return { PIH_FAULT: mode, PIH_FAULT_FILE: file, NODE_OPTIONS: "--import=" + new URL("./fault.ts", import.meta.url) };
}

test("print mode reports successful output and an explicit exit status", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await f.command({ op: "reply", text: "pih-ok" });
    const io = start(f, ["-p", "Reply with exactly: pih-ok"], fault("unset-exit-status", f.path));
    const run = await capture(io);
    assert.match(run.stdout, /^pih-ok$/m);
    assert.equal(run.code, 0, run.stderr);
});

async function stopAtPublication(io: ReturnType<typeof start>) {
    const lines = createInterface({ input: io.child.stderr });
    io.child.stdin.end();
    const diagnostics: string[] = [];
    const maxDiagnostics = 64;
    for await (const line of lines) {
        if (line === "fixture-publication-barrier") return;
        diagnostics.push(line);
        if (diagnostics.length >= maxDiagnostics) break;
    }
    throw new Error("Launcher exited before publication: " + diagnostics.join("\n"));
}

for (const boundary of ["before-publish", "after-publish"]) {
    test("P1-3 competing start and recovery " + boundary, { timeout: DEADLINE }, async (t) => {
        const f = await fixture(t);
        await f.command({ op: "reply", text: "recovered" });
        const first = start(f, ["-p", "--session", f.path, "before interrupted publication"], fault(boundary, f.path));
        await stopAtPublication(first);
        const blocked = await capture(start(f, ["-p", "--session", f.path, "cannot write"]));
        assert.match(blocked.stderr, /Session write lease is held/);
        if (boundary === "before-publish") await assert.rejects(access(f.path), { code: "ENOENT" });
        else assert.match(await readFile(f.path, "utf8"), /before interrupted publication/);
        first.child.kill("SIGKILL");
        assert.equal((await first.decision)[1], "SIGKILL");
        const recovered = await capture(start(f, ["-p", "--session", f.path, "after interrupted publication"]));
        assert.equal(recovered.code, 0, recovered.stderr);
        const entries = (await readFile(f.path, "utf8")).trimEnd().split("\n").map((line) => JSON.parse(line));
        assert.equal(entries.filter((entry) => entry.type === "session").length, 1);
        assert.ok(entries.some((entry) => entry.message?.content[0]?.text === "after interrupted publication"));
    });
}

test("P1-3 legacy migration preserves original bytes on short write and process death", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await mkdir(dirname(f.path), { recursive: true });
    const original = transcript(f.cwd, randomUUID(), 1);
    await writeFile(f.path, original);
    const full = await capture(start(f, ["-p", "--session", f.path], fault("migration-full", f.path)));
    assert.match(full.stderr, /synthetic ENOSPC/);
    assert.equal(await readFile(f.path, "utf8"), original);
    const interrupted = start(f, ["-p", "--session", f.path], fault("before-publish", f.path));
    await stopAtPublication(interrupted);
    interrupted.child.kill("SIGKILL");
    assert.equal((await interrupted.decision)[1], "SIGKILL");
    assert.equal(await readFile(f.path, "utf8"), original);
    const recovered = rpc(f, ["--session", f.path]);
    assert.equal((await recovered.send("get_state")).data.sessionFile, f.path);
    const migrated = await readFile(f.path, "utf8");
    assert.match(migrated, /"version":3/);
    assert.match(migrated, /first user/);
});

test("P1-3 -c uses the selected file when another session gets newer before main", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const root = dirname(f.path);
    const other = join(root, "other.jsonl");
    await mkdir(root, { recursive: true });
    await writeFile(f.path, transcript(f.cwd, randomUUID()));
    await writeFile(other, transcript(f.cwd, randomUUID()));
    const old = new Date("2026-01-01T00:00:00Z");
    const latest = new Date("2026-01-02T00:00:00Z");
    await utimes(other, old, old);
    await utimes(f.path, latest, latest);
    const io = rpc(f, ["-c", "--session-dir", root, "--name", "selected-once"], fault("recent-race", other));
    assert.equal((await io.send("get_state")).data.sessionFile, f.path);
    assert.match(await readFile(f.path, "utf8"), /selected-once/);
    assert.doesNotMatch(await readFile(other, "utf8"), /selected-once/);
});

test("P1-3 independent profiles share the native session resource lock", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const first = rpc(f, ["--no-extensions"]);
    const path = (await first.send("get_state")).data.sessionFile;
    const profile = join(f.root, "another-agent");
    await mkdir(profile);
    const blocked = await capture(start(f, ["--agent-dir", profile, "--session", path, "-p"]));
    assert.equal(blocked.code, 1);
    assert.match(blocked.stderr, /Session write lease is held/);
    await assert.rejects(access(path), { code: "ENOENT" });
});

test("non-runtime Pi commands pass through with their output and without session files", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const commands = [["auth", "--help"], ["install", "--help"], ["update", "--help"], ["uninstall", "--help"]];
    for (const args of commands) {
        const upstream = await capture(start(f, args, {}, piCli));
        assert.equal(upstream.code, 0, upstream.stderr);
        const wrapped = await capture(start(f, args));
        assert.equal(wrapped.code, 0, wrapped.stderr);
        assert.equal(wrapped.stdout, upstream.stdout);
        assert.equal(wrapped.stderr, upstream.stderr);
    }
    await assert.rejects(access(dirname(f.path)), { code: "ENOENT" });
});

test("P1-3 new --mode json conversation honors the requested session ID", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const id = randomUUID();
    await f.command({ op: "reply", text: "new conversation" });
    const run = await capture(start(f, ["--mode", "json", "--session-id", id, "first input"]));
    assert.equal(run.code, 0, run.stderr);
    const events = run.stdout.trimEnd().split("\n").map((line) => JSON.parse(line));
    const header = events.find((event) => event.type === "session");
    assert.equal(header.id, id);
    assert.match(run.stdout, /new conversation/);
});
