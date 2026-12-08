import assert from "node:assert/strict";
import test from "node:test";
import { processIdentity } from "../src/identity.ts";

test("process evidence can resolve a session lease across host labels", (t) => {
    const { owner, gone } = processIdentity("other-label", process.pid);
    if (!owner.boot || !owner.pidNamespace || !owner.start) {
        t.skip("requires Linux process identity");
        return;
    }
    const earlier = { ...owner, host: "previous-label" };
    assert.equal(gone(earlier, 1), false);
    const reused = { ...earlier, start: "0" };
    assert.equal(gone(reused, 1), true);
    assert.equal(gone({ ...reused, pidNamespace: "other-namespace" }, 1), false);
    assert.equal(gone({ ...reused, boot: "other-boot" }, 1), false);
});
