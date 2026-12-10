import { spawnSync } from "node:child_process";
import { readFileSync, readlinkSync } from "node:fs";
import { win32 } from "node:path";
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

// PowerShell's cold start can exceed several seconds on a busy machine; it is only the fallback.
const POWERSHELL_PROBE_MS = 15_000;

// [boot, start]: the pih CLI reads both with the same Windows calls as the Go lease.
function pihProbe(cli: string, pid: number) {
    const result = spawnSync(cli, ["process-identity", String(pid)],
        { encoding: "utf8", windowsHide: true, maxBuffer: MAX_PROCESS_OUTPUT, timeout: PROCESS_PROBE_MS });
    if (result.error) throw result.error;
    if (result.status !== 0) throw new Error("pih process probe: " + result.stderr.trim());
    const [boot = "", start = ""] = result.stdout.trim().split(/\r?\n/);
    return [boot, start];
}

function windowsProbe(pid: number, readBoot = "") {
    const cli = process.env.PIH_CLI_PATH;
    if (cli && win32.isAbsolute(cli)) {
        const [boot, start] = pihProbe(cli, pid);
        return readBoot ? [boot, start] : [start];
    }
    const root = process.env.SystemRoot;
    if (!root || !win32.isAbsolute(root)) throw new Error("Windows SystemRoot is unavailable");
    const shell = win32.join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe");
    const script = `${readBoot}
$p = Get-Process -Id ${pid} -ErrorAction SilentlyContinue
if ($null -eq $p) { 'missing' } else {
    try { $p.StartTime.ToUniversalTime().ToFileTimeUtc().ToString([Globalization.CultureInfo]::InvariantCulture) }
    catch { 'unknown' }
}`;
    const result = spawnSync(shell, ["-NoProfile", "-NonInteractive", "-Command", script],
        { encoding: "utf8", windowsHide: true, maxBuffer: MAX_PROCESS_OUTPUT, timeout: POWERSHELL_PROBE_MS });
    if (result.error) throw result.error;
    if (result.status !== 0) throw new Error("Windows process probe: " + result.stderr.trim());
    return result.stdout.trim().split(/\r?\n/);
}

function windowsIdentity(host: string, pid: number) {
    // Match the Go lease writer's registry boot counter and raw Windows FILETIME.
    const bootProbe = String.raw`
$key = 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management\PrefetchParameters'
$boot = (Get-ItemProperty -LiteralPath $key -Name BootId -ErrorAction SilentlyContinue).BootId
if ($null -eq $boot) { 'unknown' } else { 'win-boot-' + ([long]$boot -band 4294967295) }
`;
    const [boot, start] = windowsProbe(pid, bootProbe);
    const owner = { host, pid, boot: /^win-boot-\d+$/.test(boot) ? boot : "",
        pidNamespace: "", start: /^\d+$/.test(start) ? start : "" };
    return {
        owner,
        gone(other: Owner) {
            if (!owner.boot || other.boot !== owner.boot || other.pidNamespace ||
                other.host.toLowerCase() !== host.toLowerCase() ||
                !Number.isSafeInteger(other.pid) || other.pid <= 0) return false;
            const [current] = windowsProbe(other.pid);
            return current === "missing" || Boolean(other.start && /^\d+$/.test(current) && current !== other.start);
        },
    };
}

export function processIdentity(host: string, pid: number) {
    if (!host || !Number.isSafeInteger(pid) || pid <= 0) throw new Error("Host and PID are required");
    if (process.platform === "darwin") {
        return darwinIdentity(host, pid, darwinProbe("/usr/sbin/sysctl", ["-n", "kern.bootsessionuuid"]) ?? "");
    }
    if (process.platform === "win32") return windowsIdentity(host, pid);
    const boot = readIfAvailable(() => readFileSync("/proc/sys/kernel/random/boot_id", "utf8")).trim();
    const pidNamespace = readIfAvailable(() => readlinkSync("/proc/self/ns/pid"));
    const owner = { host, pid, boot, pidNamespace, start: processStat(pid).start };
    const gone = (other: Owner, _claimedAt?: number) => {
        // A shared kernel and PID namespace identify the same process table even when host labels differ.
        if (!boot || other.boot !== boot || !pidNamespace || other.pidNamespace !== pidNamespace) return false;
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
