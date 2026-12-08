import fs from "node:fs";
import { basename, dirname, isAbsolute, join, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";

const MAX_PATH_PARTS = 256;
const MAX_HEADER = 64 * 1024;

export type FilePath = string | Buffer | URL;

export function pathString(path: FilePath) {
    return path instanceof URL ? fileURLToPath(path) : path.toString();
}

export function canonical(path: FilePath) {
    let base = resolve(pathString(path));
    const parts: string[] = [];
    for (let i = 0; i < MAX_PATH_PARTS; i++) {
        try {
            return join(fs.realpathSync.native(base), ...parts);
        } catch (error) {
            if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
            if (fs.lstatSync(base, { throwIfNoEntry: false })?.isSymbolicLink()) throw error;
            parts.unshift(basename(base));
            base = dirname(base);
        }
    }
    throw new Error("Session path has too many components");
}

export function contains(root: string, path: string) {
    const suffix = relative(root, path);
    return suffix !== ".." && !suffix.startsWith(".." + sep) && !isAbsolute(suffix);
}

export function parseHeader(line: string) {
    const entry = JSON.parse(line);
    if (entry?.type !== "session" || typeof entry.id !== "string" || !entry.id) {
        throw new Error("Invalid Pi session header");
    }
    return entry as { id: string; version?: number };
}

export function readHeader(path: string) {
    const fd = fs.openSync(path, "r");
    try {
        const data = Buffer.alloc(MAX_HEADER + 1);
        const size = fs.readSync(fd, data);
        if (size === 0) return undefined;
        const end = data.subarray(0, size).indexOf(10);
        if (end < 0 && size > MAX_HEADER) throw new Error("Pi session header exceeds size limit");
        return parseHeader(data.toString("utf8", 0, end < 0 ? size : end));
    } finally {
        fs.closeSync(fd);
    }
}
