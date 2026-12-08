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

function start(pid: number) {
    const stat = readIfAvailable(() => readFileSync("/proc/" + pid + "/stat", "utf8"));
    return stat.slice(stat.lastIndexOf(")") + 1).trim().split(/\s+/)[19] ?? "";
}

export function processIdentity(host: string, pid: number) {
    if (!host || !Number.isSafeInteger(pid) || pid <= 0) throw new Error("Host and PID are required");
    const boot = readIfAvailable(() => readFileSync("/proc/sys/kernel/random/boot_id", "utf8")).trim();
    const pidNamespace = readIfAvailable(() => readlinkSync("/proc/self/ns/pid"));
    const bootStat = readIfAvailable(() => readFileSync("/proc/stat", "utf8")).match(/^btime (\d+)$/m);
    const bootMs = Number(bootStat?.[1] ?? 0) * 1000;
    const owner = { host, pid, boot, pidNamespace, start: start(pid) };
    const gone = (other: Owner, at: number) => {
        if (other.host.toLowerCase() !== host.toLowerCase() || !other.boot || !boot) return false;
        if (other.boot !== boot && bootMs > 0) return at > 0 && at < bootMs;
        if (other.boot !== boot || other.pidNamespace !== pidNamespace) return false;
        try {
            process.kill(other.pid, 0);
        } catch (error) {
            if ((error as NodeJS.ErrnoException).code === "ESRCH") return true;
            if ((error as NodeJS.ErrnoException).code !== "EPERM") throw error;
        }
        const current = start(other.pid);
        return Boolean(other.start && current && other.start !== current);
    };
    return { owner, gone };
}
