import assert from "node:assert/strict";
import { mkdtempSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { createSessionLeases } from "../src/session-lease.ts";

test("repeated opens of an inactive session use bounded lease records", {
    todo: "B18 and A20 require compatible Go and Node lease compaction",
}, (t) => {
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
    const recordLimit = 16;
    for (let i = 0; i < openCycles; i++) leases.acquire("id", "fixture").release();
    const count = readdirSync(join(root, ".pih-locks")).length;
    assert.ok(count <= recordLimit, "Expected at most " + recordLimit + " lease files, got " + count);
});
