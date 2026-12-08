import { createHash } from "node:crypto";
import fs from "node:fs";
import { join } from "node:path";

const disk = { ...fs };

const MAX_GENERATION = 1n << 62n;
const MAX_SCAN = 63;
const MAX_RECORD = 1024;
const PREFIX = 21;
const HELD = 1;
const RELEASED = 2;

export interface Owner {
    host: string;
    boot: string;
    pidNamespace: string;
    pid: number;
    start: string;
}

export type Lease = { release(): void };

export interface LeaseOptions {
    owner: Owner;
    now(): number;
    nonce(): string;
    gone(owner: Owner, claimedAt: number): boolean;
}

export function busy(path: string): NodeJS.ErrnoException {
    return Object.assign(new Error("Session write lease is held: " + path), { code: "EBUSY", path });
}

function generation(base: string, n: bigint) {
    return n === 1n ? base : base + "." + n.toString();
}

function exists(path: string) {
    return disk.statSync(path, { throwIfNoEntry: false }) !== undefined;
}

function latest(base: string) {
    let low = 0n;
    let high = 1n;
    for (let step = 0; step < MAX_SCAN && high <= MAX_GENERATION; step++) {
        if (!exists(generation(base, high))) break;
        low = high;
        high *= 2n;
    }
    for (let step = 0; step < MAX_SCAN && low + 1n < high && low < MAX_GENERATION; step++) {
        const mid = (low + high) / 2n;
        if (exists(generation(base, mid))) low = mid;
        else high = mid;
    }
    return low;
}

function encode(owner: Owner, now: number) {
    const fields = [owner.host, owner.boot, owner.pidNamespace, owner.start];
    const suffix = Buffer.from(fields.join("\0"));
    if (!owner.host || fields.some((field) => field.includes("\0")) || suffix.length + PREFIX > MAX_RECORD) {
        throw new Error("Invalid session lease identity");
    }
    const record = Buffer.alloc(PREFIX + suffix.length);
    record[0] = HELD;
    record.write("PIH1", 1);
    record.writeBigUInt64BE(BigInt(owner.pid), 5);
    record.writeBigInt64BE(BigInt(now), 13);
    suffix.copy(record, PREFIX);
    return record;
}

function read(path: string) {
    const fd = disk.openSync(path, "r");
    const buffer = Buffer.alloc(MAX_RECORD + 1);
    let count: number;
    try {
        count = disk.readSync(fd, buffer);
    } finally {
        disk.closeSync(fd);
    }
    const state = buffer[0];
    const [host, boot, pidNamespace, start, extra] = buffer.toString("utf8", PREFIX, count).split("\0");
    const pid = Number(buffer.readBigUInt64BE(5));
    if (count < PREFIX || count > MAX_RECORD || buffer.toString("ascii", 1, 5) !== "PIH1" ||
        (state !== HELD && state !== RELEASED) || !host || start === undefined ||
        extra !== undefined || !Number.isSafeInteger(pid) || pid <= 0) {
        throw new Error("Invalid session lease record: " + path);
    }
    return { state, owner: { host, boot, pidNamespace, start, pid }, claimedAt: Number(buffer.readBigInt64BE(13)) };
}

function release(path: string) {
    const fd = disk.openSync(path, "r+");
    try {
        if (disk.writeSync(fd, Buffer.of(RELEASED), 0, 1, 0) !== 1) {
            throw new Error("Short session lease release: " + path);
        }
    } finally {
        disk.closeSync(fd);
    }
}

function writeRecord(fd: number, data: Buffer) {
    try {
        if (disk.writeSync(fd, data) !== data.length) throw new Error("Short session lease claim");
    } finally {
        disk.closeSync(fd);
    }
}

function publish(dir: string, file: string, options: LeaseOptions) {
    disk.mkdirSync(dir, { mode: 0o700, recursive: true });
    const temp = join(dir, ".claim-" + options.nonce());
    const record = encode(options.owner, options.now());
    const fd = disk.openSync(temp, "wx", 0o600);
    try {
        writeRecord(fd, record);
    } catch (error) {
        disk.unlinkSync(temp);
        throw error;
    }
    try {
        disk.linkSync(temp, file);
    } catch (error) {
        // A lost NFS reply can report failure after the server made the link.
        if (disk.statSync(temp).nlink !== 2) {
            if ((error as NodeJS.ErrnoException).code === "EEXIST") throw busy(file);
            throw error;
        }
    } finally {
        disk.unlinkSync(temp);
    }
}

export function createSessionLeases(root: string, options: LeaseOptions) {
    const dir = join(root, ".pih-locks");
    return {
        acquire(kind: "id" | "path", key: string): Lease {
            const digest = createHash("sha256").update(key).digest("hex");
            const base = join(dir, kind + "-" + digest + ".lease");
            const n = latest(base);
            if (n > 0n) {
                const current = read(generation(base, n));
                if (current.state === HELD && !options.gone(current.owner, current.claimedAt)) throw busy(key);
            }
            if (n === MAX_GENERATION) throw new Error("Session lease generation limit: " + key);
            const file = generation(base, n + 1n);
            publish(dir, file, options);
            return { release: () => release(file) };
        },
    };
}

// The caller supplies a canonical path. M02 uses the returned value as an ID key.
export function sessionLeaseKey(path: string, id: string) {
    return createHash("sha256").update(path).update("\0").update(id).digest("hex");
}
