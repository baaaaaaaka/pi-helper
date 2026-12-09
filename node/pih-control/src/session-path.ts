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

export function sessionStorageRoot(directory: string) {
    const project = basename(directory);
    const root = dirname(directory);
    // The Go daemon uses the default Pi sessions directory for project-scoped files.
    return project.startsWith("--") && project.endsWith("--") && basename(root) === "sessions" ? root : directory;
}

export function contains(root: string, path: string) {
    const suffix = relative(root, path);
    return suffix !== ".." && !suffix.startsWith(".." + sep) && !isAbsolute(suffix);
}

function headerCandidate(line: string) {
    let entry: unknown;
    try {
        entry = JSON.parse(line);
    } catch (error) {
        if (!(error instanceof SyntaxError)) throw error;
        return;
    }
    if (!entry) return;
    return requireHeader(entry as { type?: string; id?: string; version?: number });
}

function requireHeader(entry: { type?: string; id?: string; version?: number }) {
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
        const limit = Math.min(size, MAX_HEADER);
        let start = 0;
        let malformed = false;
        for (let i = 0; i <= limit; i++) {
            if (i < limit && data[i] !== 10) continue;
            if (i === limit && size > MAX_HEADER && data[i] !== 10) break;
            const line = data.toString("utf8", start, i).trim();
            if (line) {
                const header = headerCandidate(line);
                if (header) return header;
                malformed = true;
            }
            start = i + 1;
        }
        if (size > MAX_HEADER) throw new Error("Pi session header exceeds size limit");
        if (malformed) throw new Error("Invalid Pi session header");
        return undefined;
    } finally {
        fs.closeSync(fd);
    }
}
