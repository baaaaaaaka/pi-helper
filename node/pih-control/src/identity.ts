import { spawnSync } from "node:child_process";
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

const MAX_PROCESS_OUTPUT = 64 * 1024;
const PROCESS_PROBE_MS = 2000;

function darwinProbe(command: string, args: string[]) {
    const result = spawnSync(command, args, { encoding: "utf8", env: { LC_ALL: "C" },
        maxBuffer: MAX_PROCESS_OUTPUT, timeout: PROCESS_PROBE_MS });
    if (result.error) throw result.error;
    if (result.status !== 0 && result.stdout.trim() === "" && result.stderr.trim() === "" && command === "/bin/ps") return undefined;
    if (result.status !== 0) throw new Error(command + ": " + result.stderr.trim());
    return result.stdout.trim();
}

type ProcessSample = { start: string; state: string };

function darwinProcessStat(pid: number): ProcessSample | undefined {
    const output = darwinProbe("/bin/ps", ["-p", String(pid), "-o", "lstart=", "-o", "stat="]);
    if (!output) return undefined;
    const match = /^(.{24})\s+([^\s]+)/.exec(output);
    if (!match) throw new Error("Invalid Darwin process start time");
    return { start: match[1], state: match[2] };
}

export function darwinIdentity(host: string, pid: number, boot: string,
    stat: (pid: number) => ProcessSample | undefined = darwinProcessStat) {
    const owner = { host, pid, boot, pidNamespace: "", start: stat(pid)?.start ?? "" };
    return {
        owner,
        gone(other: Owner) {
            if (!boot || other.boot !== boot || other.host.toLowerCase() !== host.toLowerCase()) return false;
            const current = stat(other.pid);
            return !current || current.state.startsWith("Z") || Boolean(other.start && current.start !== other.start);
        },
    };
}

export function darwinProcessCommand(pid: number) {
    return darwinProbe("/bin/ps", ["-ww", "-p", String(pid), "-o", "command="]);
}

export function processIdentity(host: string, pid: number) {
    if (!host || !Number.isSafeInteger(pid) || pid <= 0) throw new Error("Host and PID are required");
    if (process.platform === "darwin") {
        return darwinIdentity(host, pid, darwinProbe("/usr/sbin/sysctl", ["-n", "kern.bootsessionuuid"]) ?? "");
    }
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
