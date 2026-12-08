import { readFileSync, readlinkSync } from "node:fs";
import type { Owner } from "./session-lease.ts";

function readIfAvailable<T>(read: () => T): T | "" {
    try {
        return read();
    } catch (error) {
        const code = (error as NodeJS.ErrnoException).code;
        if (code !== "ENOENT" && code !== "EACCES" && code !== "EPERM" && code !== "ESRCH") throw error;
        return "";
    }
}

function processStat(pid: number) {
    const stat = readIfAvailable(() => readFileSync("/proc/" + pid + "/stat", "utf8"));
    const fields = stat.slice(stat.lastIndexOf(")") + 1).trim().split(/\s+/);
    return { state: fields[0], start: fields[19] ?? "" };
}

export function processIdentity(host: string, pid: number) {
    if (!host || !Number.isSafeInteger(pid) || pid <= 0) throw new Error("Host and PID are required");
    const boot = readIfAvailable(() => readFileSync("/proc/sys/kernel/random/boot_id", "utf8")).trim();
    const pidNamespace = readIfAvailable(() => readlinkSync("/proc/self/ns/pid"));
    const bootStat = readIfAvailable(() => readFileSync("/proc/stat", "utf8")).match(/^btime (\d+)$/m);
    const bootMs = Number(bootStat?.[1] ?? 0) * 1000;
    const owner = { host, pid, boot, pidNamespace, start: processStat(pid).start };
    const gone = (other: Owner, at: number) => {
        if (!other.boot || !boot) return false;
        if (other.boot !== boot) {
            return other.host.toLowerCase() === host.toLowerCase() && bootMs > 0 && at > 0 && at < bootMs;
        }
        // A shared kernel and PID namespace identify the same process table even when host labels differ.
        if (!pidNamespace || other.pidNamespace !== pidNamespace) return false;
        try {
            process.kill(other.pid, 0);
        } catch (error) {
            if ((error as NodeJS.ErrnoException).code === "ESRCH") return true;
            if ((error as NodeJS.ErrnoException).code !== "EPERM") throw error;
        }
        const current = processStat(other.pid);
        return current.state === "Z" || current.state === "X" ||
            Boolean(other.start && current.start && other.start !== current.start);
    };
    return { owner, gone };
}
