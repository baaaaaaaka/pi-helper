import { spawnSync } from "node:child_process";
import { closeSync, openSync, readSync } from "node:fs";
import { constants } from "node:os";
import { resolve } from "node:path";
import { darwinProcessCommand, processIdentity } from "../../pih-control/src/identity.ts";
import type { Owner } from "../../pih-control/src/session-lease.ts";

const MAX_COMMAND_LINE = 64 * 1024;

export function isHostOwner(owner: Owner, local: Owner, hostEntry: string) {
    if (owner.host.toLowerCase() !== local.host.toLowerCase() || !local.boot || !owner.start ||
        owner.boot !== local.boot || owner.pidNamespace !== local.pidNamespace) return false;
    if (process.platform === "darwin") return isDarwinHost(owner, hostEntry);
    try {
        const fd = openSync("/proc/" + owner.pid + "/cmdline", "r");
        const data = Buffer.alloc(MAX_COMMAND_LINE);
        const [, first, second] = readCommandLine(fd, data).split("\0", 4);
        // The daemon sets this V8 option to keep idle compaction within its CPU budget.
        const script = first === "--memory-reducer-gc-count=1" ? second : first;
        return script !== undefined && resolve(script) === hostEntry &&
            processIdentity(local.host, owner.pid).owner.start === owner.start;
    } catch (error) {
        if (["ENOENT", "ESRCH", "EACCES", "EPERM"].includes((error as NodeJS.ErrnoException).code ?? "")) return false;
        throw error;
    }
}

function isDarwinHost(owner: Owner, hostEntry: string) {
    const command = darwinProcessCommand(owner.pid);
    if (!command || processIdentity(owner.host, owner.pid).owner.start !== owner.start) return false;
    const match = /^(?:.*?[/\\])?node (?:--memory-reducer-gc-count=1 )?/.exec(command);
    return match !== null && command.slice(match[0].length).startsWith(hostEntry + " ");
}

function readCommandLine(fd: number, data: Buffer) {
    try {
        return data.toString("utf8", 0, readSync(fd, data));
    } finally {
        closeSync(fd);
    }
}

export function runChild(path: string, args: string[]) {
    const child = spawnSync(path, args, { stdio: "inherit" });
    if (child.error) throw child.error;
    if (child.signal) return 128 + constants.signals[child.signal];
    return child.status ?? 1;
}

export function restartLauncher(args: string[]) {
    const argv = [...process.execArgv, process.argv[1], ...args];
    if (process.execve && process.platform !== "win32" && process.platform !== "ibmi") {
        process.execve(process.execPath, [process.execPath, ...argv], process.env);
    }
    return runChild(process.execPath, argv);
}
