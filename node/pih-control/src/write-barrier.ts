import { AsyncLocalStorage } from "node:async_hooks";
import { createHash } from "node:crypto";
import fs from "node:fs";
import childProcess from "node:child_process";
import { syncBuiltinESMExports } from "node:module";
import { basename, dirname, extname, join, resolve, sep } from "node:path";
import { canonical, contains, pathString, readHeader, sessionStorageRoot } from "./session-path.ts";
import { createSessionLeases, legacySessionLeaseKey, sessionLeaseKey } from "./session-lease.ts";
import type { FilePath } from "./session-path.ts";
import type { Lease, LeaseOptions } from "./session-lease.ts";

const MAX_OPEN = 128;
const INTERNAL_PREFIX = ".pih-stage-";
const { O_ACCMODE, O_APPEND, O_CREAT, O_EXCL, O_RDONLY, O_RDWR, O_TRUNC, O_WRONLY } = fs.constants;
const WRITE_ACCESS = O_ACCMODE ?? (O_WRONLY | O_RDWR);

type Claim = { path: string; pathLease?: Lease; idLease?: Lease; id?: string };
type Write = { claim: Claim; temp?: string; failed?: Error; appendSize?: number };
type Operation = (...args: any[]) => any;
type Scope = { directory: string } | { external: Set<string> };

function flags(value: string | number | undefined) {
    if (typeof value === "number") return value;
    switch (value ?? "r") {
        case "r": case "rs": case "sr": return O_RDONLY;
        case "r+": case "rs+": case "sr+": return O_RDWR;
        case "w": return O_WRONLY | O_CREAT | O_TRUNC;
        case "w+": return O_RDWR | O_CREAT | O_TRUNC;
        case "wx": case "xw": return O_WRONLY | O_CREAT | O_EXCL | O_TRUNC;
        case "wx+": case "xw+": return O_RDWR | O_CREAT | O_EXCL | O_TRUNC;
        case "a": case "as": case "sa": return O_WRONLY | O_CREAT | O_APPEND;
        case "a+": case "as+": case "sa+": return O_RDWR | O_CREAT | O_APPEND;
        case "ax": case "xa": return O_WRONLY | O_CREAT | O_EXCL | O_APPEND;
        case "ax+": case "xa+": return O_RDWR | O_CREAT | O_EXCL | O_APPEND;
        default: throw new TypeError("Unsupported open flag: " + value);
    }
}

function writeAccess(flag: string | number | undefined) {
    return Boolean(flags(flag) & (WRITE_ACCESS | O_CREAT | O_TRUNC | O_APPEND));
}

function releaseClaim(claim: Claim) {
    try {
        claim.idLease?.release();
    } finally {
        claim.pathLease?.release();
    }
}

function restricted(path: string) {
    return Object.assign(new Error("Unsupported session directory mutation: " + path), { code: "ENOTSUP", path });
}

function sessionStat(path: string) {
    const stat = fs.statSync(path, { throwIfNoEntry: false });
    // Path-based leases cannot fence writes through a second hard link.
    if (stat?.isFile() && stat.nlink > 1) throw restricted(path);
    return stat;
}

function replacements() {
    const undo: (() => void)[] = [];
    return {
        replace(target: object, name: string, make: (original: Operation) => Operation) {
            const original = target[name];
            target[name] = make(original);
            undo.unshift(() => { target[name] = original; });
        },
        restore() {
            for (const restore of undo) restore();
            syncBuiltinESMExports();
        },
    };
}

function claimFiles(scope: Scope, options: LeaseOptions) {
    const leasesFor = (path: string) => {
        const directory = extname(path) === ".jsonl" ? sessionStorageRoot(dirname(path)) :
            "directory" in scope ? scope.directory : dirname(path);
        return createSessionLeases(directory, options);
    };
    const pinned = new Map<string, Claim>();
    const scoped = (path: string) => "directory" in scope ? contains(scope.directory, path) : scope.external.has(path);
    const locate = (path: FilePath) => {
        const lexical = resolve(pathString(path));
        let physical: string;
        try {
            physical = canonical(lexical);
        } catch (error) {
            if (scoped(lexical)) throw error;
            return undefined;
        }
        if (!scoped(lexical) && !scoped(physical)) return undefined;
        if (!scoped(physical) || physical.split(sep).includes(".pih-locks") ||
            basename(physical).startsWith(INTERNAL_PREFIX)) throw restricted(lexical);
        return physical;
    };
    const promote = (claim: Claim, id: string) => {
        if (claim.id === id) return;
        if (claim.id !== undefined) throw new Error("Session header ID changed: " + claim.path);
        const leases = leasesFor(claim.path);
        const key = sessionLeaseKey(claim.path, id);
        const legacy = legacySessionLeaseKey(claim.path, id);
        if (key !== legacy) leases.checkLegacy("id", legacy);
        claim.idLease = leases.acquire("id", key);
        claim.id = id;
    };
    const claim = (path: string): Claim => {
        const existing = pinned.get(path);
        if (existing) {
            sessionStat(path);
            return existing;
        }
        const leases = leasesFor(path);
        leases.checkLegacy("path", path);
        const result: Claim = { path, pathLease: leases.acquire("path", path) };
        try {
            const stat = sessionStat(path);
            if (stat && extname(path) === ".jsonl") {
                const header = readHeader(path);
                if (header) promote(result, header.id);
            }
            if (result.idLease) {
                result.pathLease!.release();
                delete result.pathLease;
            }
            return result;
        } catch (error) {
            releaseClaim(result);
            throw error;
        }
    };
    return { locate, claim, promote, pinned };
}

class SessionWrites {
    readonly records = new Map<number, Write>();
    private readonly open = fs.openSync;
    private readonly close = fs.closeSync;
    private readonly unlink = fs.unlinkSync;
    private readonly rename = fs.renameSync;
    private readonly copy = fs.copyFileSync;
    private readonly truncate = fs.ftruncateSync;
    private readonly files: ReturnType<typeof claimFiles>;
    private readonly replacement: AsyncLocalStorage<"replacement">;

    constructor(files: ReturnType<typeof claimFiles>, replacement: AsyncLocalStorage<"replacement">) {
        this.files = files;
        this.replacement = replacement;
    }

    release(claim: Claim) {
        if (this.files.pinned.get(claim.path) !== claim) releaseClaim(claim);
    }

    private stageFor(path: string) {
        const key = createHash("sha256").update(path).digest("hex");
        const temp = join(dirname(path), INTERNAL_PREFIX + key);
        if (fs.existsSync(temp)) this.unlink(temp);
        return temp;
    }

    private assertAvailable(path: string, exclusive: number) {
        if ([...this.records.values()].some((entry) => entry.claim.path === path)) throw restricted(path);
        if (exclusive && fs.existsSync(path)) {
            throw Object.assign(new Error("Session file exists: " + path), { code: "EEXIST" });
        }
    }

    start(path: string, flag: string | number, mode: number | string | undefined) {
        if (this.records.size >= MAX_OPEN) throw new Error("Too many outstanding session writes");
        const bits = flags(flag);
        const claim = this.files.claim(path);
        try {
            this.assertAvailable(path, bits & O_EXCL);
            const needsStaging = (bits & O_TRUNC) || (!fs.existsSync(path) && (bits & O_CREAT));
            const temp = needsStaging ? this.stageFor(path) : undefined;
            const fd = this.open(temp ?? path, temp ? "wx" : flag, mode ?? 0o600);
            const appendSize = !needsStaging && (bits & O_APPEND) ? fs.fstatSync(fd).size : undefined;
            this.records.set(fd, { claim, temp, appendSize });
            return fd;
        } catch (error) {
            this.release(claim);
            throw error;
        }
    }

    private publish(record: Write) {
        const { temp, claim } = record;
        if (!temp) return;
        if (extname(claim.path) === ".jsonl") {
            const header = readHeader(temp);
            if (!header) throw new Error("Empty Pi session publication");
            this.files.promote(claim, header.id);
        }
        const changing = this.replacement.getStore();
        if (changing && this.files.pinned.size >= MAX_OPEN && !this.files.pinned.has(claim.path)) {
            throw new Error("Too many pinned sessions");
        }
        this.rename(temp, claim.path);
        if (changing) this.files.pinned.set(claim.path, claim);
        if (claim.idLease && claim.pathLease) {
            claim.pathLease.release();
            delete claim.pathLease;
        }
    }

    private cleanup(record: Write) {
        try {
            if (record.temp && fs.existsSync(record.temp)) this.unlink(record.temp);
        } finally {
            this.release(record.claim);
        }
    }

    finish(fd: number) {
        const record = this.records.get(fd);
        if (!record) return this.close(fd);
        this.records.delete(fd);
        try {
            this.close(fd);
            if (!record.failed) this.publish(record);
        } finally {
            this.cleanup(record);
        }
    }

    guard<T>(fd: number, act: () => T) {
        const record = this.records.get(fd);
        if (!record) return act();
        if (record.failed) throw record.failed;
        try {
            return act();
        } catch (error) {
            record.failed = error as Error;
            if (record.appendSize !== undefined) {
                try {
                    this.truncate(fd, record.appendSize);
                } catch (failure) {
                    throw new AggregateError([error, failure], "Cannot roll back session append");
                }
            }
            throw error;
        }
    }

    copyInto(source: FilePath, path: string, mode: number) {
        const record: Write = { claim: this.files.claim(path) };
        try {
            this.assertAvailable(path, mode & fs.constants.COPYFILE_EXCL);
            record.temp = this.stageFor(path);
            this.copy(source, record.temp, mode);
            this.publish(record);
        } finally {
            this.cleanup(record);
        }
    }
}

function patchSync(patch: ReturnType<typeof replacements>, files: ReturnType<typeof claimFiles>,
    writes: SessionWrites) {
    patch.replace(fs, "openSync", (open) => (path, flag = "r", mode) => {
        const target = writeAccess(flag) ? files.locate(path) : undefined;
        return target ? writes.start(target, flag, mode) : open(path, flag, mode);
    });
    patch.replace(fs, "closeSync", () => writes.finish.bind(writes));
    for (const [name, defaultFlag] of [["writeFileSync", "w"], ["appendFileSync", "a"]] as const) {
        patch.replace(fs, name, (original) => (path, data, options) => {
            if (typeof path === "number") return writes.guard(path, () => original(path, data, options));
            const target = files.locate(path);
            if (!target) return original(path, data, options);
            const flags = options?.flag ?? defaultFlag;
            const fd = writes.start(target, flags, options?.mode);
            try {
                return writes.guard(fd, () => original(fd, data, options));
            } finally {
                writes.finish(fd);
            }
        });
    }
    patch.replace(fs, "copyFileSync", (copy) => (source, target, mode = 0) => {
        const path = files.locate(target);
        return path ? writes.copyInto(source, path, mode) : copy(source, target, mode);
    });
}

function withMutations(paths: FilePath[], files: ReturnType<typeof claimFiles>,
    writes: SessionWrites, act: () => unknown) {
    const claims: Claim[] = [];
    try {
        for (const name of new Set(paths.map(files.locate))) {
            if (!name) continue;
            if (fs.statSync(name, { throwIfNoEntry: false })?.isDirectory()) throw restricted(name);
            claims.push(files.claim(name));
        }
        return act();
    } finally {
        for (const claim of claims.reverse()) writes.release(claim);
    }
}

function patchPathMutations(patch: ReturnType<typeof replacements>, files: ReturnType<typeof claimFiles>,
    writes: SessionWrites) {
    const methods = { unlink: 1, rm: 1, rename: 2, truncate: 1, rmdir: 1, symlink: 2 };
    for (const [name, paths] of Object.entries(methods)) {
        const sync = name + "Sync";
        patch.replace(fs, sync, (apply) => (...args) => withMutations(args.slice(0, paths), files, writes,
            () => apply(...args)));
        patchPathDispatch(patch, name, (args) => args.slice(0, paths).some(files.locate));
    }
    patch.replace(fs, "linkSync", (link) => (source, destination) => {
        const target = files.locate(source) ?? files.locate(destination);
        if (target) throw restricted(target);
        return link(source, destination);
    });
    patchPathDispatch(patch, "link", (args) => args.slice(0, 2).some(files.locate));
}

function patchPathDispatch(patch: ReturnType<typeof replacements>, name: string, scoped: (args: unknown[]) => unknown) {
    const sync = name + "Sync";
    patch.replace(fs.promises, name, (apply) => async (...args) =>
        scoped(args) ? fs[sync](...args) : apply(...args));
    patch.replace(fs, name, (apply) => (...args) => {
        if (!scoped(args)) return apply(...args);
        const callback = args.pop();
        queueMicrotask(() => callWithCallback(callback, () => fs[sync](...args)));
    });
}

function callWithCallback(callback: Operation, act: () => number | undefined, written?: unknown[]) {
    let result: number | undefined;
    try {
        result = act();
    } catch (error) {
        if (written) callback(error, 0, ...written);
        else callback(error);
        return;
    }
    if (written) callback(null, result, ...written);
    else callback(null);
}

function patchOtherWrites(patch: ReturnType<typeof replacements>, files: ReturnType<typeof claimFiles>, writes: SessionWrites) {
    for (const name of ["writeFile", "appendFile", "copyFile"] as const) {
        const targetIndex = name === "copyFile" ? 1 : 0;
        patchPathDispatch(patch, name, (args) => {
            const path = args[targetIndex];
            return typeof path === "number" ? writes.records.has(path) : files.locate(path as FilePath);
        });
    }
    patch.replace(fs.promises, "open", (open) => async (path, flag, ...args) => {
        if (writeAccess(flag) && files.locate(path)) throw restricted(pathString(path));
        return await open(path, flag, ...args);
    });
    patch.replace(fs, "open", (open) => (path, flag, ...args) => {
        if (!writeAccess(flag) || !files.locate(path)) return open(path, flag, ...args);
        const callback = args.pop();
        queueMicrotask(() => callback(restricted(pathString(path))));
    });
    patch.replace(fs, "createWriteStream", (create) => (path, options) => {
        if (path != null && files.locate(path)) throw restricted(pathString(path));
        return create(path, options);
    });
}

function patchDescriptors(patch: ReturnType<typeof replacements>, writes: SessionWrites) {
    for (const name of ["write", "writev", "ftruncate", "close"] as const) {
        const sync = name + "Sync";
        if (name !== "close") {
            patch.replace(fs, sync, (apply) => (fd, ...args) => writes.guard(fd, () => apply(fd, ...args)));
        }
        patch.replace(fs, name, (apply) => (fd, ...args) => {
            if (!writes.records.has(fd)) return apply(fd, ...args);
            const callback = args.pop();
            const written = name === "write" || name === "writev" ? [args[0]] : undefined;
            queueMicrotask(() => callWithCallback(callback, () => fs[sync](fd, ...args), written));
        });
    }
}

export function installWriteBarrier(sessionRoot: string, options: LeaseOptions) {
    return installBarrier({ directory: canonical(sessionRoot) }, options);
}

export function installFileWriteBarrier(options: LeaseOptions) {
    const external = new Set<string>();
    const barrier = installBarrier({ external }, options);
    return {
        ...barrier,
        pin(file: string) {
            const path = canonical(file);
            if (external.has(path)) return barrier.pin(path);
            if (external.size >= MAX_OPEN) throw new Error("Too many external Pi sessions");
            external.add(path);
            try {
                return barrier.pin(path);
            } catch (error) {
                external.delete(path);
                throw error;
            }
        },
        retain(path?: string) {
            barrier.retain(path);
            for (const file of external) if (file !== path) external.delete(file);
        },
    };
}

function installBarrier(scope: Scope, options: LeaseOptions) {
    const files = claimFiles(scope, options);
    const replacement = new AsyncLocalStorage<"replacement">();
    const writes = new SessionWrites(files, replacement);
    const patch = replacements();
    patchSync(patch, files, writes);
    patchPathMutations(patch, files, writes);
    patchOtherWrites(patch, files, writes);
    patchDescriptors(patch, writes);
    patch.replace(childProcess, "spawnSync", (spawn) => (command, args, ...rest) => {
        if (basename(command) !== "trash" || !Array.isArray(args)) return spawn(command, args, ...rest);
        const targets = args.filter((arg) => arg !== "--");
        try {
            return withMutations(targets, files, writes, () => spawn(command, args, ...rest));
        } catch (error) {
            return { status: null, error, stdout: "", stderr: "" };
        }
    });
    syncBuiltinESMExports();
    return {
        pin(path: string) {
            const target = files.locate(path);
            if (!target) throw restricted(path);
            if (files.pinned.size >= MAX_OPEN && !files.pinned.has(target)) throw new Error("Too many pinned sessions");
            files.pinned.set(target, files.claim(target));
            return target;
        },
        unpin(path: string) {
            const claim = files.pinned.get(path);
            if (!claim) return;
            releaseClaim(claim);
            files.pinned.delete(path);
        },
        replacing<T>(action: () => T) {
            return replacement.run("replacement", action);
        },
        retain(path?: string) {
            for (const pinned of files.pinned.keys()) {
                if (pinned !== path) this.unpin(pinned);
            }
        },
        close() {
            patch.restore();
            this.retain();
        },
    };
}
