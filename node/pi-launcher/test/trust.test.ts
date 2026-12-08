import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { DEADLINE, native } from "../../pih-host/test/fixture.ts";
import { appears, capture, fixture, pi, rpc, start, transcript } from "./fixture.ts";

async function withBridge(f) {
    const path = join(f.agentDir, "settings.json");
    const settings = JSON.parse(await readFile(path, "utf8"));
    const bridge = fileURLToPath(new URL("../../pih-bridge", import.meta.url));
    await writeFile(path, JSON.stringify({ ...settings, packages: [bridge] }));
    await writeFile(join(f.cwd, ".pi", "extensions", "trust.ts"), `
        export default (pi) => {
            pi.on("session_start", () => pi.appendEntry("pih.test.project", true));
        };
    `);
}

async function entries(path: string) {
    return (await readFile(path, "utf8")).trimEnd().split("\n").map((line) => JSON.parse(line));
}

test("P1-9 global bridge trusts undecided projects and honors a saved parent denial", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await withBridge(f);
    await mkdir(dirname(f.path), { recursive: true });
    const other = join(dirname(f.path), "denied.jsonl");
    const store = new pi.ProjectTrustStore(f.agentDir);
    await f.command({ op: "reply", text: "allowed" });
    await native(f, "--session", f.path, "-p", "first");
    const allowed = await entries(f.path);
    assert.equal(allowed.find((entry) => entry.customType === "pih.bridge")?.data.source, "direct");
    assert.equal(allowed.some((entry) => entry.customType === "pih.test.project"), true);
    assert.equal(store.get(f.cwd), null);
    store.set(f.root, false);
    await f.command({ op: "reply", text: "denied" });
    await native(f, "--session", other, "-p", "second");
    const denied = await entries(other);
    assert.equal(denied.some((entry) => entry.customType === "pih.test.project"), false);
    assert.equal(new pi.ProjectTrustStore(f.agentDir).get(f.cwd), false);
});

test("P1-9 explicit trust protects a saved allow and suppresses duplicate bridge markers", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await withBridge(f);
    await mkdir(join(f.agentDir, "extensions"));
    await writeFile(join(f.agentDir, "extensions", "override.ts"), `
        export default (pi) => {
            pi.on("project_trust", () => ({ trusted: "no", remember: true }));
        };
    `);
    new pi.ProjectTrustStore(f.agentDir).set(f.cwd, true);
    await f.command({ op: "reply", text: "allowed" });
    const result = await capture(start(f, ["--session", f.path, "-p", "trust"]));
    assert.equal(result.code, 0, result.stderr);
    const records = await entries(f.path);
    assert.equal(records.some((entry) => entry.customType === "pih.test.project"), true);
    assert.deepEqual(records.filter((entry) => entry.customType === "pih.bridge").map((entry) => entry.data.source),
        ["launcher"]);
    assert.equal(new pi.ProjectTrustStore(f.agentDir).get(f.cwd), true);
});

async function logTrust(f) {
    await mkdir(join(f.agentDir, "extensions"));
    await writeFile(join(f.agentDir, "extensions", "log.ts"), `
        import { writeFileSync } from "node:fs";
        import { join } from "node:path";
        export default (pi) => {
            pi.on("project_trust", () => ({ trusted: "yes", remember: true }));
            pi.on("session_start", (_, ctx) => {
                const name = ctx.sessionManager.getSessionId();
                writeFileSync(join(${JSON.stringify(f.root)}, name), String(ctx.isProjectTrusted()));
            });
        };
    `);
}

test("P1-9 same-directory replacement keeps trust and cross-directory restart resolves it again",
    { timeout: DEADLINE }, async (t) => {
        const f = await fixture(t);
        const targetCwd = join(f.root, "other");
        await mkdir(targetCwd);
        await mkdir(dirname(f.path), { recursive: true });
        await logTrust(f);
        const store = new pi.ProjectTrustStore(f.agentDir);
        store.set(f.cwd, true);
        store.set(targetCwd, false);
        const localId = randomUUID();
        const otherId = randomUUID();
        const local = join(dirname(f.path), "local.jsonl");
        const target = join(dirname(f.path), "other.jsonl");
        await writeFile(local, transcript(f.cwd, localId));
        await writeFile(target, transcript(targetCwd, otherId));
        const io = rpc(f, ["--session", f.path]);
        assert.equal((await io.send("get_state")).data.sessionFile, f.path);
        assert.deepEqual((await io.send("switch_session", { sessionPath: local })).data, { cancelled: false });
        assert.equal(await readFile(join(f.root, localId), "utf8"), "true");
        const restarted = appears(f, join(f.root, otherId));
        assert.deepEqual((await io.send("switch_session", { sessionPath: target })).data, { cancelled: true });
        await restarted;
        assert.equal((await io.send("get_state")).data.sessionFile, target);
        assert.equal(await readFile(join(f.root, otherId), "utf8"), "false");
        assert.equal(new pi.ProjectTrustStore(f.agentDir).get(targetCwd), false);
    });
