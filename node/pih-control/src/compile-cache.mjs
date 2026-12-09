import { createHash } from "node:crypto";
import {
    lstatSync, mkdirSync, openSync, opendirSync, closeSync, readSync, unlinkSync, rmdirSync,
} from "node:fs";
import * as nodeModule from "node:module";
import { homedir } from "node:os";
import { dirname, isAbsolute, join } from "node:path";
import { fileURLToPath } from "node:url";

const maxManifest = 64 * 1024;
const maxBytes = 64 * 1024 * 1024;
const maxFiles = 8192;
const maxBuckets = 64;
const maxRootEntries = 8192;
const keepBuckets = 16;
const bucketName = /^[a-f0-9]{24}$/;
const nodeDirectory = /^v[\w.-]+-[a-f0-9]+(?:-\d+)?$/;
const cacheFile = /^[a-f0-9]{8}$/;

function piVersion(entry) {
    if (!entry) return "tools";
    const file = entry.startsWith("file:") ? fileURLToPath(entry) : entry;
    const manifest = join(dirname(file), "..", "package.json");
    try {
        const fd = openSync(manifest, "r");
        try {
            const data = Buffer.alloc(maxManifest);
            const length = readSync(fd, data);
            const pkg = JSON.parse(data.toString("utf8", 0, length));
            if (pkg.name === "@earendil-works/pi-coding-agent" && typeof pkg.version === "string") return pkg.version;
        } finally {
            closeSync(fd);
        }
    } catch (error) {
        if (error.code !== "ENOENT" && !(error instanceof SyntaxError)) throw error;
    }
    // An external entry can be a wrapper or an unpackaged development build.
    return entry;
}

function scan(path, limit, take) {
    const dir = opendirSync(path);
    try {
        for (let i = 0; i < limit; i++) {
            const item = dir.readSync();
            if (!item) return true;
            take(item);
        }
        return dir.readSync() === null;
    } finally {
        dir.closeSync();
    }
}

function ifPresent(work) {
    try {
        return work();
    } catch (error) {
        if (error.code !== "ENOENT") throw error;
    }
}

function removeEmpty(path) {
    try {
        rmdirSync(path);
    } catch (error) {
        if (error.code !== "ENOTEMPTY" && error.code !== "EEXIST") throw error;
    }
}

function trimDirectory(path, budget) {
    let kept = false;
    const complete = scan(path, maxFiles * 2, (item) => {
        if (!item.isFile() || !cacheFile.test(item.name)) return;
        const file = join(path, item.name);
        ifPresent(() => {
            const { size } = lstatSync(file);
            if (size > budget.bytes || budget.files === 0) unlinkSync(file);
            else {
                budget.bytes -= size;
                budget.files--;
                kept = true;
            }
        });
    });
    if (!complete) reportLimit();
    return kept || !complete;
}

function trimBucket(bucket, budget, active) {
    const complete = scan(bucket, maxBuckets, (item) => {
        if (item.isDirectory() && nodeDirectory.test(item.name)) {
            const dir = join(bucket, item.name);
            ifPresent(() => {
                if (!trimDirectory(dir, budget) && dir !== active) removeEmpty(dir);
            });
        }
    });
    if (!complete) reportLimit();
    else if (!active) removeEmpty(bucket);
}

function trim(root, active) {
    const budget = { bytes: maxBytes, files: maxFiles };
    const activeBucket = dirname(active);
    const others = [];
    const complete = scan(root, maxRootEntries, (item) => {
        if (item.isDirectory() && bucketName.test(item.name) && join(root, item.name) !== activeBucket) {
            others.push(item.name);
        }
    });
    // Keep the running version first. Competing processes can repopulate evicted cache files.
    trimBucket(activeBucket, budget, active);
    others.sort();
    for (const [index, name] of others.entries()) {
        const remaining = index < keepBuckets - 1 ? budget : { bytes: 0, files: 0 };
        ifPresent(() => trimBucket(join(root, name), remaining));
    }
    if (!complete) reportLimit();
}

function reportLimit() {
    report("Node compile cache exceeded directory entry limit");
}

function report(error) {
    process.stderr.write("pih: Node compile cache: " + String(error?.message ?? error) + "\n");
}

function userCache() {
    const home = homedir();
    if (!home) return;
    let base;
    switch (process.platform) {
    case "win32": base = process.env.LOCALAPPDATA; break;
    case "darwin": base = join(home, "Library", "Caches"); break;
    default: base = process.env.XDG_CACHE_HOME || join(home, ".cache");
    }
    if (base && isAbsolute(base)) return join(base, "pih", "node-compile");
}

export function startCompileCache(entry, root = process.env.PIH_COMPILE_CACHE_ROOT ?? userCache()) {
    delete process.env.PIH_COMPILE_CACHE_ROOT;
    if (!root || typeof nodeModule.enableCompileCache !== "function" ||
        nodeModule.getCompileCacheDir() || process.env.NODE_DISABLE_COMPILE_CACHE !== undefined) return;
    try {
        const key = createHash("sha256").update(process.version + "\0" + piVersion(entry)).digest("hex").slice(0, 24);
        const dir = join(root, key);
        mkdirSync(dir, { recursive: true, mode: 0o700 });
        const cache = nodeModule.enableCompileCache(dir);
        if (cache.status === nodeModule.constants.compileCacheStatus.FAILED) report(cache.message);
        if (cache.status !== nodeModule.constants.compileCacheStatus.ENABLED) return;
        const nodeDir = nodeModule.getCompileCacheDir();
        let checked;
        const flush = () => {
            try {
                nodeModule.flushCompileCache();
                const revision = lstatSync(nodeDir, { bigint: true }).ctimeNs;
                if (revision !== checked) {
                    trim(root, nodeDir);
                    checked = lstatSync(nodeDir, { bigint: true }).ctimeNs;
                }
            } catch (error) {
                report(error);
            }
        };
        process.once("exit", flush);
        return flush;
    } catch (error) {
        report(error);
    }
}

if (import.meta.url.startsWith("data:")) {
    const entry = process.env.PIH_COMPILE_CACHE_PI;
    delete process.env.PIH_COMPILE_CACHE_PI;
    // Restore user flags before Pi, npm, or a tool starts any children.
    const suffix = (entry ? " --disable-warning=UNDICI-EHPA" : "") + " --import=" + import.meta.url;
    const options = process.env.NODE_OPTIONS ?? "";
    if (options.endsWith(suffix)) {
        if (options === suffix) delete process.env.NODE_OPTIONS;
        else process.env.NODE_OPTIONS = options.slice(0, -suffix.length);
    }
    startCompileCache(entry);
}
