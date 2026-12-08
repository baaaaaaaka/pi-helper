import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { sessionLeaseKey } from "../../pih-control/src/session-lease.ts";
import { installWriteBarrier } from "../../pih-control/src/write-barrier.ts";
import { DEADLINE, fixture, pi, runtime } from "./fixture.ts";

const options = { ...processIdentity("pih-test", process.pid), now: () => 1, nonce: randomUUID };

test("P1-16 Go leases fence Pi open repair, rename, delete and the first child write", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const session = await runtime(f);
    f.cleanup(() => session.dispose());
    await f.command({ op: "reply", text: "persisted" });
    await session.session.prompt("create");
    const root = dirname(f.path);
    const key = sessionLeaseKey(f.path, session.session.sessionId);
    const truncated = fs.readFileSync(f.path).toString("utf8").trimEnd();
    fs.writeFileSync(f.path, truncated);
    assert.deepEqual(await f.command({ op: "lease", root, key }), { held: true });
    const barrier = installWriteBarrier(root, options);
    f.cleanup(async () => barrier.close());
    assert.throws(() => pi.SessionManager.open(f.path), { code: "EBUSY" });
    assert.throws(() => fs.renameSync(f.path, join(root, "renamed.jsonl")), { code: "EBUSY" });
    await assert.rejects(fs.promises.unlink(f.path), { code: "EBUSY" });
    assert.ok(fs.readFileSync(f.path, "utf8") === truncated);
    await f.command({ op: "unlease", key });
    barrier.pin(f.path);
    const owner = pi.SessionManager.open(f.path);
    assert.equal(owner.getSessionId(), session.session.sessionId);
    assert.deepEqual(await f.command({ op: "lease", root, key }), { held: false });
    const child = barrier.replacing(() => owner.createBranchedSession(owner.getLeafId()!));
    assert.ok(child);
    assert.equal(pi.SessionManager.open(child).getHeader()?.parentSession, f.path);
    const childKey = sessionLeaseKey(child, owner.getSessionId());
    assert.deepEqual(await f.command({ op: "lease", root, key: childKey }), { held: false });
});

test("P1-16 ENOSPC rolls back an append and removes a staged first publication", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const raw = fs.writeFileSync;
    const error = Object.assign(new Error("synthetic short write"), { code: "ENOSPC" });
    fs.writeFileSync = (path, data, opts) => {
        if (typeof path === "number" && typeof data === "string" && data.includes("FAIL")) {
            raw(path, data.slice(0, 5), opts);
            throw error;
        }
        raw(path, data, opts);
    };
    f.cleanup(async () => { fs.writeFileSync = raw; });
    const root = dirname(f.path);
    const barrier = installWriteBarrier(root, options);
    f.cleanup(async () => barrier.close());
    fs.mkdirSync(root, { recursive: true });
    const header = '{"type":"session","id":"initial","version":3}\n';
    const fd = fs.openSync(f.path, "wx");
    fs.writeFileSync(fd, header);
    assert.equal(fs.existsSync(f.path), false);
    assert.throws(() => fs.writeFileSync(fd, "FAIL"), { code: "ENOSPC" });
    fs.closeSync(fd);
    assert.equal(fs.existsSync(f.path), false);
    assert.deepEqual(fs.readdirSync(root).filter((name) => name.startsWith(".pih-stage-")), []);
    fs.writeFileSync(f.path, header, { flag: "wx" });
    assert.throws(() => fs.appendFileSync(f.path, "FAIL_APPEND"), { code: "ENOSPC" });
    assert.equal(fs.readFileSync(f.path, "utf8"), header);
    fs.appendFileSync(f.path, '{"type":"custom","id":"next"}\n');
    assert.equal(fs.readFileSync(f.path, "utf8"), header + '{"type":"custom","id":"next"}\n');
});

test("protected descriptor callbacks return the original write data", async (t) => {
    const f = await fixture(t);
    const root = dirname(f.path);
    fs.mkdirSync(root, { recursive: true });
    const header = Buffer.from('{"type":"session","id":"callbacks","version":3}\n');
    fs.writeFileSync(f.path, header);
    const barrier = installWriteBarrier(root, options);
    f.cleanup(async () => barrier.close());
    const fd = fs.openSync(f.path, "a");
    const buf = Buffer.from("buffer");
    const vec = [Buffer.from("vec"), Buffer.from("tor")];
    const assertWrite = (data, bytes, write) => new Promise<void>((resolve, reject) => {
        write((error, count, original) => {
            if (error) return reject(error);
            try {
                assert.equal(count, bytes);
                assert.equal(original, data);
                resolve();
            } catch (failure) {
                reject(failure);
            }
        });
    });
    try {
        await assertWrite(buf, buf.length, (done) => fs.write(fd, buf, 0, buf.length, null, done));
        await assertWrite("text", 4, (done) => fs.write(fd, "text", null, "utf8", done));
        await assertWrite(vec, 6, (done) => fs.writev(fd, vec, null, done));
    } finally {
        await new Promise<void>((resolve, reject) => fs.close(fd, (error) => error ? reject(error) : resolve()));
    }
    const guarded = fs.openSync(f.path, "r+");
    const writeError = await new Promise((resolve) => fs.write(guarded, buf, -1, 1, null, (...args) => resolve(args)));
    fs.closeSync(guarded);
    assert.equal(writeError[0].code, "ERR_OUT_OF_RANGE");
    assert.equal(writeError[1], 0);
    assert.equal(writeError[2], buf);
    assert.equal(fs.readFileSync(f.path, "utf8"), header.toString() + "buffertextvector");
});
