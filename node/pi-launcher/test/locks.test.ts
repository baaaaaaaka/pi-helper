import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { SessionLocks } from "../src/locks.ts";

const options = { ...processIdentity("launcher-test", process.pid), nonce: randomUUID, now: () => 1 };
const header = '{"type":"session","id":"fixture","version":3}\n';

function setup(t) {
    const home = fs.mkdtempSync(join(tmpdir(), "pih-locks-"));
    const root = join(home, ".pi", "agent", "sessions");
    fs.mkdirSync(root, { recursive: true });
    t.after(() => fs.rmSync(home, { recursive: true, force: true }));
    return { home, root };
}

test("pinning a project session leaves sibling files alone", async (t) => {
    const { home, root } = setup(t);
    const project = join(home, "project");
    fs.mkdirSync(project);
    const session = join(project, "chat.jsonl");
    fs.writeFileSync(session, header);
    const locks = new SessionLocks(options, [root]);
    try {
        locks.pin(session);
        const notes = await fs.promises.open(join(project, "notes.txt"), "w");
        await notes.close();
        fs.writeFileSync(join(project, "data.jsonl"), '{"arbitrary":true}\n');
        assert.throws(() => fs.createWriteStream(session), { code: "ENOTSUP" });
    } finally {
        locks.close();
    }
});

test("the launcher can pin a session saved directly in home", (t) => {
    const { home, root } = setup(t);
    const session = join(home, "chat.jsonl");
    fs.writeFileSync(session, header);
    const locks = new SessionLocks(options, [root]);
    try {
        assert.equal(locks.pin(session), session);
    } finally {
        locks.close();
    }
});

test("a hard-linked session cannot obtain separate leases for its two names", (t) => {
    const { root } = setup(t);
    const first = join(root, "first.jsonl");
    const other = join(root, "other.jsonl");
    fs.writeFileSync(first, header);
    fs.linkSync(first, other);
    const locks = new SessionLocks(options, [root]);
    try {
        assert.throws(() => locks.pin(first), { code: "ENOTSUP" });
        assert.throws(() => locks.pin(other), { code: "ENOTSUP" });
    } finally {
        locks.close();
    }
    fs.unlinkSync(other);
    const managed = new SessionLocks(options, [root]);
    try {
        managed.pin(first);
        assert.throws(() => fs.linkSync(first, other), { code: "ENOTSUP" });
    } finally {
        managed.close();
    }
});
