import { createHash } from "node:crypto";
import fs from "node:fs";
import { dirname, join } from "node:path";
import type { SessionManager } from "@earendil-works/pi-coding-agent";

type Entries = [NonNullable<ReturnType<SessionManager["getHeader"]>>, ...ReturnType<SessionManager["getEntries"]>];
type Checkpoint = { draft: string; leaf: string | null; entryCount?: number; unpublished?: Entries };

const MAX_CHECKPOINT = 16 * 1024 * 1024;
const MAX_UNPUBLISHED_ENTRIES = 4096;

function location(root: string, path: string, id: string | null) {
    const identity = JSON.stringify([path, id]);
    const key = createHash("sha256").update(identity).digest("hex");
    return join(root, "host-checkpoints", key);
}

export function saveCheckpoint(root: string, path: string, session: SessionManager, draft: string, nonce: string) {
    const published = fs.statSync(path, { throwIfNoEntry: false }) !== undefined;
    const id = published || draft ? session.getSessionId() : null;
    const file = location(root, path, id);
    const checkpoint: Checkpoint = { draft, leaf: session.getLeafId(), entryCount: session.getEntryCount() };
    if (published) return writeCheckpoint(file, checkpoint, nonce);
    const header = session.getHeader();
    if (!header || session.getEntryCount() > MAX_UNPUBLISHED_ENTRIES) throw new Error("Invalid unpublished session");
    const entries: Entries = [header, ...session.getEntries()];
    if (!draft) return writeCheckpoint(file, { ...checkpoint, unpublished: entries }, nonce);
    const jsonl = entries.map((entry) => JSON.stringify(entry) + "\n").join("");
    if (Buffer.byteLength(jsonl) > MAX_CHECKPOINT) throw new Error("Unpublished session is too large");
    // Save the draft before publishing through the same staged write barrier as Pi's first turn.
    writeCheckpoint(file, checkpoint, nonce);
    fs.mkdirSync(dirname(path), { recursive: true, mode: 0o700 });
    fs.writeFileSync(path, jsonl, { flag: "wx", mode: 0o600 });
}

function writeCheckpoint(file: string, checkpoint: Checkpoint, nonce: string) {
    const data = JSON.stringify(checkpoint);
    if (Buffer.byteLength(data) > MAX_CHECKPOINT) throw new Error("Host checkpoint is too large");
    fs.mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
    const temp = file + "." + nonce;
    const fd = fs.openSync(temp, "wx", 0o600);
    try {
        try {
            fs.writeFileSync(fd, data);
            fs.fsyncSync(fd);
        } finally {
            fs.closeSync(fd);
        }
        fs.renameSync(temp, file);
    } catch (error) {
        fs.rmSync(temp, { force: true });
        throw error;
    }
}

function readCheckpoint(fd: number): Checkpoint {
    const size = fs.fstatSync(fd).size;
    if (size === 0 || size > MAX_CHECKPOINT) throw new Error("Invalid host checkpoint size");
    const data = Buffer.alloc(size);
    if (fs.readSync(fd, data) !== size) throw new Error("Incomplete host checkpoint");
    const value = JSON.parse(data.toString("utf8")) as Checkpoint;
    if (!value || typeof value.draft !== "string" || !(value.leaf === null || typeof value.leaf === "string")) {
        throw new Error("Invalid host checkpoint");
    }
    return value;
}

export function restoreCheckpoint(root: string, session: SessionManager) {
    const path = session.getSessionFile()!;
    const published = fs.statSync(path, { throwIfNoEntry: false }) !== undefined;
    const file = location(root, path, published ? session.getSessionId() : null);
    let fd: number;
    try {
        fd = fs.openSync(file, "r");
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code === "ENOENT") return;
        throw error;
    }
    let value: Checkpoint;
    try {
        value = readCheckpoint(fd);
    } finally {
        fs.closeSync(fd);
    }
    if (!published) {
        const entries = value.unpublished;
        if (!Array.isArray(entries) || entries.length > MAX_UNPUBLISHED_ENTRIES + 1 ||
            entries[0]?.type !== "session") throw new Error("Invalid unpublished session checkpoint");
        // Pi keeps setup entries in memory before the first conversation write.
        const manager = session as unknown as { _loadEntries(entries: Entries): void };
        manager._loadEntries(entries);
    }
    // A newer transcript takes precedence over the saved navigation position.
    if (!published || value.entryCount === session.getEntryCount()) {
        if (value.leaf === null) session.resetLeaf();
        else session.branch(value.leaf);
    }
    return { draft: value.draft, consume: () => fs.unlinkSync(file) };
}
