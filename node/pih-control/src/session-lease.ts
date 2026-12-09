import { createHash } from "node:crypto";
import fs from "node:fs";
import { dirname, join, relative, sep } from "node:path";
import { contains, sessionStorageRoot } from "./session-path.ts";

const disk = { ...fs };

const MAX_GENERATION = 1n << 40n;
const MAX_SCAN = 41;
const KEEP_GENERATIONS = 2n;
const RECLAIM_BATCH = 64n;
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
    let low = watermark(base + ".head");
    let high = low;
    for (let distance = 1n; distance <= MAX_GENERATION && low < MAX_GENERATION; distance *= 2n) {
        high = low + distance < MAX_GENERATION ? low + distance : MAX_GENERATION;
        if (!exists(generation(base, high))) break;
        low = high;
    }
    for (let step = 0; step < MAX_SCAN && low + 1n < high && low < MAX_GENERATION; step++) {
        const mid = (low + high) / 2n;
        if (exists(generation(base, mid))) low = mid;
        else high = mid;
    }
    return low;
}

function missing(error: unknown) {
    return (error as NodeJS.ErrnoException).code === "ENOENT";
}

function watermark(path: string): bigint {
    let fd: number;
    try {
        fd = disk.openSync(path, "r");
    } catch (error) {
        if (missing(error)) return 0n;
        throw error;
    }
    try {
        const stat = disk.fstatSync(fd, { bigint: true });
        if (!stat.isFile() || stat.size > MAX_GENERATION) throw new Error("Invalid session lease watermark: " + path);
        return stat.size;
    } finally {
        disk.closeSync(fd);
    }
}

// File length cannot move backwards when an old NFS write arrives late.
function advance(path: string, n: bigint) {
    const fd = disk.openSync(path, disk.constants.O_WRONLY | disk.constants.O_CREAT, 0o600);
    try {
        if (disk.writeSync(fd, Buffer.of(1), 0, 1, Number(n - 1n)) !== 1) throw new Error("Short session lease watermark write");
    } finally {
        disk.closeSync(fd);
    }
}

function reclaim(base: string, through: bigint) {
    const gc = base + ".gc";
    const cursor = watermark(gc);
    const limit = through < cursor + RECLAIM_BATCH ? through : cursor + RECLAIM_BATCH;
    for (let n = cursor + 1n; n <= limit; n++) removeGeneration(base, n);
    if (limit > cursor) advance(gc, limit);
}

function removeGeneration(base: string, n: bigint) {
    try {
        disk.unlinkSync(generation(base, n));
    } catch (error) {
        if (!missing(error)) throw error;
    }
}

function commit(base: string, n: bigint) {
    const head = base + ".head";
    // Reopen the stable watermark after linking to reject obsolete claims
    // made with stale directory entries.
    if (n <= watermark(head)) {
        removeGeneration(base, n);
        throw busy(base);
    }
    advance(head, n);
    if (n > KEEP_GENERATIONS) reclaim(base, n - KEEP_GENERATIONS);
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
    let fd: number;
    try {
        fd = disk.openSync(path, "r+");
    } catch (error) {
        if (missing(error)) return;
        throw error;
    }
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
            const value = kind === "path" ? pathKey(root, key) : key;
            const base = leaseBase(dir, kind, value);
            disk.mkdirSync(dir, { mode: 0o700, recursive: true });
            disk.closeSync(disk.openSync(base + ".head", disk.constants.O_RDWR | disk.constants.O_CREAT, 0o600));
            const n = latest(base);
            if (n > 0n) checkWriter(base, n, key, options);
            if (n === MAX_GENERATION) throw new Error("Session lease generation limit: " + key);
            const file = generation(base, n + 1n);
            publish(dir, file, options);
            try {
                commit(base, n + 1n);
            } catch (error) {
                release(file);
                throw error;
            }
            return { release: () => release(file) };
        },
        checkLegacy(kind: "id" | "path", key: string) {
            const base = leaseBase(dir, kind, key);
            if (exists(generation(base, 1n))) checkWriter(base, latest(base), key, options);
        },
    };
}

function checkWriter(base: string, n: bigint, key: string, options: LeaseOptions) {
    try {
        const current = read(generation(base, n));
        if (current.state === HELD && !options.gone(current.owner, current.claimedAt)) throw busy(key);
    } catch (error) {
        if (missing(error)) throw busy(key);
        throw error;
    }
}

function pathKey(root: string, path: string) {
    return (contains(root, path) ? relative(root, path) : path).split(sep).join("/");
}

// The root and path must use the same mount prefix.
export function sessionLeaseKey(path: string, id: string, root = sessionStorageRoot(dirname(path))) {
    return createHash("sha256").update(pathKey(root, path)).update("\0").update(id).digest("hex");
}

function leaseBase(dir: string, kind: "id" | "path", key: string) {
    const digest = createHash("sha256").update(key).digest("hex");
    return join(dir, kind + "-" + digest + ".lease");
}

export function legacySessionLeaseKey(path: string, id: string) {
    return createHash("sha256").update(path).update("\0").update(id).digest("hex");
}
