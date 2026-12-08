import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import { join } from "node:path";
import { processIdentity } from "../../node/pih-control/src/identity.ts";
import { installWriteBarrier } from "../../node/pih-control/src/write-barrier.ts";

const root = process.argv[2];
const sessions = join(root, "sessions");
const fill = join(root, "fill");
const large = "X".repeat(768 * 1024);
const header = JSON.stringify({ type: "session", version: 3, id: "disk-budget" }) + "\n";

function message(id: string, parentId: string | null, content: string) {
    return JSON.stringify({ type: "message", id, parentId, message: { role: "user", content } }) + "\n";
}

function runCase(name: string, write: (path: string, first: string) => void) {
    const path = join(sessions, name + ".jsonl");
    const first = message("first", null, "initial");
    const next = message("second", "first", large);
    const original = fs.existsSync(path) ? fs.readFileSync(path, "utf8") : undefined;
    fs.writeFileSync(fill, Buffer.alloc(1536 * 1024));
    try {
        assert.throws(() => write(path, first), { code: "ENOSPC" });
        assert.equal(fs.existsSync(path) ? fs.readFileSync(path, "utf8") : undefined, original);
        assert.deepEqual(fs.readdirSync(sessions).filter((entry) => entry.startsWith(".pih-stage-")), []);
    } finally {
        fs.unlinkSync(fill);
    }
    write(path, first);
    if (original === undefined) fs.appendFileSync(path, next);
    const reopened = fs.readFileSync(path, "utf8").trimEnd().split("\n").map((line) => JSON.parse(line));
    assert.equal(reopened.length, 3);
    assert.equal(reopened[0].type, "session");
    assert.equal(reopened[1].parentId, null);
    assert.equal(reopened[2].parentId, reopened[1].id);
    assert.equal(reopened[2].message.content, large);
    fs.unlinkSync(path);
    console.log(name + ": partial append rolled back; reopened one header and two entries");
}

fs.mkdirSync(sessions);
const write = fs.writeFileSync;
let shortWrites = 0;
fs.writeFileSync = (path, data, opts) => {
    const before = typeof path === "number" ? fs.fstatSync(path).size : 0;
    try {
        write(path, data, opts);
    } catch (error) {
        if (typeof path === "number" && error.code === "ENOSPC" && fs.fstatSync(path).size > before) shortWrites++;
        throw error;
    }
};
const barrier = installWriteBarrier(sessions, { ...processIdentity("perf", process.pid), now: () => 1, nonce: randomUUID });
try {
    fs.writeFileSync(join(sessions, "existing.jsonl"), header + message("first", null, "initial"), { flag: "wx" });
    runCase("existing", (path) => fs.appendFileSync(path, message("second", "first", large)));
    runCase("first-publication", (path, first) => {
        const fd = fs.openSync(path, "wx");
        try {
            fs.writeFileSync(fd, header);
            // Pi's first entry can include a large attachment. Keep its ID
            // and parent while filling the staged file before publication.
            fs.writeFileSync(fd, first.replace("initial", large));
        } finally {
            fs.closeSync(fd);
        }
    });
    assert.equal(shortWrites, 2);
    console.log("tmpfs produced " + shortWrites + " verified kernel short writes");
} finally {
    barrier.close();
    fs.writeFileSync = write;
}
