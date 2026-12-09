import { createHash } from "node:crypto";
import assert from "node:assert/strict";
import { closeSync, mkdirSync, openSync, mkdtempSync, readdirSync, realpathSync, rmSync, symlinkSync, writeFileSync, writeSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { installWriteBarrier } from "../src/write-barrier.ts";
import { createSessionLeases, sessionLeaseKey } from "../src/session-lease.ts";

test("repeated opens of an inactive session use bounded lease records", (t) => {
    const root = mkdtempSync(join(tmpdir(), "pih-lease-"));
    t.after(() => rmSync(root, { recursive: true }));
    let nonce = 0;
    const leases = createSessionLeases(root, {
        owner: { host: "fixture", boot: "boot", pidNamespace: "ns", pid: 1, start: "0" },
        now: () => 1,
        nonce: () => String(++nonce),
        gone: () => false,
    });
    const openCycles = 32;
    const recordLimit = 4;
    for (let i = 0; i < openCycles; i++) leases.acquire("id", "fixture").release();
    const count = readdirSync(join(root, ".pih-locks")).length;
    assert.ok(count <= recordLimit, "Expected at most " + recordLimit + " lease files, got " + count);
});

test("mount aliases share the path and session ID leases", (t) => {
    const dir = mkdtempSync(join(tmpdir(), "pih-lease-"));
    t.after(() => rmSync(dir, { recursive: true }));
    const a = join(dir, "a");
    const b = join(dir, "b");
    mkdirSync(a);
    symlinkSync(a, b, "junction");
    const paths = [join(a, "--project--", "work.jsonl"), join(b, "--project--", "work.jsonl")];
    let nonce = 0;
    const options = {
        owner: { host: "fixture", boot: "boot", pidNamespace: "ns", pid: 1, start: "0" },
        now: () => 1,
        nonce: () => String(++nonce),
        gone: () => false,
    };
    const first = createSessionLeases(a, options);
    const second = createSessionLeases(b, options);
    for (const [kind, keyA, keyB] of [
        ["path", ...paths],
        ["id", sessionLeaseKey(paths[0], "work", a), sessionLeaseKey(paths[1], "work", b)],
    ] as const) {
        const held = first.acquire(kind, keyA);
        try {
            assert.throws(() => second.acquire(kind, keyB), { code: "EBUSY" });
        } finally {
            held.release();
        }
        second.acquire(kind, keyB).release();
    }
});

test("rc.3 absolute path and ID leases still fence a new writer", (t) => {
    const dir = realpathSync(mkdtempSync(join(tmpdir(), "pih-lease-upgrade-")));
    const root = join(dir, "sessions");
    const project = join(root, "--project--");
    const path = join(project, "work.jsonl");
    const locks = join(root, ".pih-locks");
    mkdirSync(project, { recursive: true });
    mkdirSync(locks);
    writeFileSync(path, '{"type":"session","id":"legacy","version":3}\n');
    const oldID = createHash("sha256").update(path + "\0legacy").digest("hex");
    const record = Buffer.concat([Buffer.from([1]), Buffer.from("PIH1"), Buffer.alloc(16), Buffer.from(["old", "boot-old", "ns", "1"].join("\0"))]);
    record.writeBigUInt64BE(7n, 5);
    const descriptors = [["path", path], ["id", oldID]].map(([kind, key]) => {
        const digest = createHash("sha256").update(key).digest("hex");
        const file = join(locks, kind + "-" + digest + ".lease");
        writeFileSync(file, record);
        return openSync(file, "r+");
    });
    let nonce = 0;
    const barrier = installWriteBarrier(root, {
        owner: { host: "new", boot: "boot-new", pidNamespace: "ns", pid: 1, start: "0" },
        now: () => 2,
        nonce: () => String(++nonce),
        gone: () => false,
    });
    t.after(() => {
        barrier.close();
        for (const fd of descriptors) closeSync(fd);
        rmSync(dir, { recursive: true });
    });
    for (const fd of descriptors) {
        assert.throws(() => barrier.pin(path), { code: "EBUSY" });
        writeSync(fd, Buffer.from([2]), 0, 1, 0);
    }
    assert.equal(barrier.pin(path), path);
});
