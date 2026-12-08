import type { Args } from "@earendil-works/pi-coding-agent";

const MAX_ARGS = 16_384;
const selectors = new Set(["--session", "--session-id", "--fork", "-c", "--continue", "-r", "--resume"]);
const trustFlags = new Set(["--approve", "-a", "--no-approve", "-na"]);
const oneShot = new Set([
    ...selectors, ...trustFlags, "--name", "-n", "--print", "-p", "--no-session", "--session-dir",
]);
const valueFlags = new Set([
    "--provider", "--model", "--api-key", "--system-prompt", "--append-system-prompt", "--name", "-n",
    "--session", "--session-id", "--fork", "--session-dir", "--models", "--tools", "-t", "--exclude-tools",
    "-xt", "--thinking", "--export", "--extension", "-e", "--skill", "--prompt-template", "--theme",
]);
const optionalValues = new Set(["--mode", "--use-theme", "--tui-mode", "--list-models"]);
const switches = new Set([
    ...selectors, ...trustFlags, "--help", "-h", "--version", "-v", "--no-session", "--no-tools", "-nt",
    "--no-builtin-tools", "-nbt", "--no-extensions", "-ne", "--no-mcp", "--no-skills", "-ns",
    "--no-prompt-templates", "-np", "--no-themes", "--no-context-files", "-nc", "--verbose", "--offline",
]);

function takesValue(arg: string, next?: string) {
    if (next === undefined) return false;
    if (valueFlags.has(arg)) return true;
    if (arg === "--print" || arg === "-p") {
        return !next.startsWith("@") && (!next.startsWith("-") || next.startsWith("---"));
    }
    if (optionalValues.has(arg)) return !next.startsWith("-") && (arg !== "--list-models" || !next.startsWith("@"));
    return arg.startsWith("--") && !arg.includes("=") && !switches.has(arg) &&
        !next.startsWith("-") && !next.startsWith("@");
}

function rewrite(args: string[], omit: ReadonlySet<string>, add: string[],
    positions: "keep" | "drop" = "keep") {
    if (args.length > MAX_ARGS) throw new Error("Too many Pi arguments");
    const flags = [...add];
    for (let i = 0; i < args.length; i++) {
        const arg = args[i];
        if (arg === "--") return positions === "keep" ? flags.concat(args.slice(i)) : flags;
        const end = i + (takesValue(arg, args[i + 1]) ? 2 : 1);
        if (!omit.has(arg) && (positions === "keep" || arg.startsWith("-"))) flags.push(...args.slice(i, end));
        i = end - 1;
    }
    return flags;
}

export function forSession(args: string[], path: string) {
    return rewrite(args, selectors, ["--session", path]);
}

export function forTrust(args: string[], decision: "allow" | "deny") {
    return rewrite(args, trustFlags, [decision === "allow" ? "--approve" : "--no-approve"]);
}

export function forRestart(args: string[], path: string, sessionDir?: string) {
    const target = ["--session", path];
    if (sessionDir !== undefined) target.push("--session-dir", sessionDir);
    return rewrite(args, oneShot, target, "drop");
}

export function nativeCommand(first?: string) {
    return first !== undefined && ["install", "remove", "uninstall", "update", "list", "config", "auth", "mcp"].includes(first);
}

export function invalidSessionArgs(parsed: Args) {
    const selector = parsed.session || parsed.continue || parsed.resume;
    return (parsed.fork && (selector || parsed.noSession)) ||
        (parsed.sessionId !== undefined && selector) ||
        (parsed.mode === "rpc" && parsed.fileArgs.length > 0);
}
