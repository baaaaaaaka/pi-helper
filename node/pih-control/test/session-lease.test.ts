import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readdirSync, rmSync, symlinkSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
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
