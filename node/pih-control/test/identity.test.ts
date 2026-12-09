import assert from "node:assert/strict";
import test from "node:test";
import { processIdentity } from "../src/identity.ts";

test("process evidence can resolve a session lease across host labels", (t) => {
    const { owner, gone } = processIdentity("other-label", process.pid);
    if (!owner.boot || !owner.pidNamespace || !owner.start) {
        t.skip("requires Linux process identity");
        return;
    }
    assert.equal(gone({ ...owner, boot: "previous-boot" }, 1), false);
    const earlier = { ...owner, host: "previous-label" };
    assert.equal(gone(earlier, 1), false);
    const reused = { ...earlier, start: "0" };
    assert.equal(gone(reused, 1), true);
    assert.equal(gone({ ...reused, pidNamespace: "other-namespace" }, 1), false);
    assert.equal(gone({ ...reused, boot: "other-boot" }, 1), false);
});

test("Darwin uses boot and ps start evidence to distinguish dead or reused writers", async () => {
    const { darwinIdentity } = await import("../src/identity.ts");
    const sample = (pid: number) => pid === 10 ? { start: "Mon Dec  7 17:15:00 2026", state: "S" } : undefined;
    const { owner, gone } = darwinIdentity("mac", 10, "boot", sample);
    assert.equal(gone(owner), false);
    assert.equal(gone({ ...owner, pid: 11 }), true);
    assert.equal(gone({ ...owner, start: "reused" }), true);
    assert.equal(gone({ ...owner, host: "other", pid: 11 }), false);
    assert.equal(gone({ ...owner, boot: "earlier" }), false);
    assert.equal(gone({ ...owner, boot: "other" }), false);
});

test("Windows writes the native boot and process start values to its lease", { skip: process.platform !== "win32" }, () => {
    const { owner, gone } = processIdentity("windows-fixture", process.pid);
    assert.match(owner.boot, /^win-boot-\d+$/);
    assert.match(owner.start, /^\d+$/);
    assert.equal(owner.pidNamespace, "");
    assert.equal(gone(owner), false);
    assert.equal(gone({ ...owner, start: "0" }), true);
    assert.equal(gone({ ...owner, host: "different-host", start: "0" }), false);
    assert.equal(gone({ ...owner, boot: "other-boot", start: "0" }), false);
});
