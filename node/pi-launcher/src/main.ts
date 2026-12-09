import type { Args } from "@earendil-works/pi-coding-agent";
import { randomUUID } from "node:crypto";
import { hostname } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { startCompileCache } from "../../pih-control/src/compile-cache.mjs";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { canonical } from "../../pih-control/src/session-path.ts";
import { identify, LAUNCHER_PID_ENV } from "../../pih-bridge/src/identity.ts";
import { forRestart, forSession, forTrust, invalidSessionArgs, nativeCommand } from "./args.ts";
import { protectRename } from "../../pih-control/src/session-selector.ts";
import { createGuard, protectReplacements } from "./guard.ts";
import { HeldSessionError, SessionLocks } from "./locks.ts";
import { loadPi } from "./pi.ts";
import type { NativePi } from "./pi.ts";
import { isHostOwner, restartLauncher, runChild } from "./process.ts";
import { prepareSession, usePrepared, workspace } from "./target.ts";

function trustedArgs(native: NativePi, agentDir: string, cwd: string, args: string[]) {
    const saved = new native.pi.ProjectTrustStore(agentDir).get(cwd);
    return forTrust(args, saved === false ? "deny" : "allow");
}

function pinStartup(locks: SessionLocks, local: ReturnType<typeof processIdentity>["owner"]) {
    const defaultHost = fileURLToPath(new URL("../../pih-host/src/main.ts", import.meta.url));
    const hostEntry = resolve(process.env.PIH_HOST_ENTRY ?? defaultHost);
    return (file: string) => {
        try {
            return locks.pin(file);
        } catch (error) {
            if (!(error instanceof HeldSessionError) || !error.owner || !isHostOwner(error.owner, local, hostEntry)) {
                throw error;
            }
            process.exit(runChild(process.env.PIH_OPEN_BIN || "pih", ["open", error.path]));
        }
    };
}

function invalidId(native: NativePi, id?: string) {
    if (id === undefined) return false;
    try {
        native.assertValidSessionId(id);
        return false;
    } catch {
        // main() renders Pi's argument diagnostic.
        return true;
    }
}

function installExit(locks: SessionLocks, restart: () => string[] | undefined) {
    const onExit = (code: number) => {
        try {
            locks.close();
            const args = code === 0 ? restart() : undefined;
            if (args) process.exitCode = restartLauncher(args);
        } catch (error) {
            console.error(String(error));
            process.exitCode = 1;
        }
    };
    process.once("exit", onExit);
    return () => { process.off("exit", onExit); };
}

async function launch(native: NativePi, raw: string[]) {
    const { pi } = native;
    const cli = native.applyAgentDirArg(raw);
    if (cli.kind === "error" || nativeCommand(cli.args[0])) return pi.main(raw);
    const args = cli.args;
    const parsed = pi.parseArgs(args);
    if (parsed.version || parsed.export || invalidSessionArgs(parsed) ||
        parsed.diagnostics.some((d) => d.type === "error") || invalidId(native, parsed.sessionId)) {
        return pi.main(raw);
    }

    const cwd = process.cwd();
    const agentDir = pi.getAgentDir();
    if (parsed.help || parsed.listModels !== undefined) return pi.main(trustedArgs(native, agentDir, cwd, args));
    if (parsed.offline) process.env.PI_OFFLINE = "1";
    return await runSession(native, parsed, args, cwd, agentDir);
}

async function runSession(native: NativePi, parsed: Args, args: string[], cwd: string, agentDir: string) {
    const { pi } = native;
    const where = workspace(native, parsed, cwd, agentDir);
    const identity = processIdentity(process.env.PIH_HOST_ID || hostname(), process.pid);
    const roots = [join(agentDir, "sessions")];
    if (where.sessionDir) roots.push(where.sessionDir);
    const locks = new SessionLocks({ ...identity, now: Date.now, nonce: randomUUID }, roots);
    const guard = createGuard(native, locks, cwd);
    const stopExit = installExit(locks, () => {
        const next = guard.transition();
        return next.kind === "restart" ? forRestart(args, next.path, where.sessionDir) : undefined;
    });
    const restoreRuntime = protectReplacements(native, locks, guard);
    const restoreRename = protectRename(pi.SessionSelectorComponent.prototype);
    const previousPid = process.env[LAUNCHER_PID_ENV];
    process.env[LAUNCHER_PID_ENV] = String(process.pid);
    try {
        const prepared = parsed.noSession ? undefined :
            await prepareSession(native, parsed, where, locks, pinStartup(locks, identity.owner));
        if (!prepared && !parsed.noSession) {
            console.log("No session selected");
            return;
        }
        const path = prepared?.getSessionFile();
        const target = prepared && !native.getMissingSessionCwdIssue(prepared, cwd) ? prepared.getCwd() : cwd;
        const fixed = path ? forSession(args, canonical(path)) : args;
        const restore = usePrepared(pi, prepared);
        try {
            const extensionFactories = parsed.noExtensions ? [guard.factory] : [guard.factory, identify("launcher")];
            await pi.main(trustedArgs(native, agentDir, target, fixed), { extensionFactories });
        } finally {
            restore();
        }
    } finally {
        if (previousPid === undefined) delete process.env[LAUNCHER_PID_ENV];
        else process.env[LAUNCHER_PID_ENV] = previousPid;
        restoreRename();
        restoreRuntime();
        stopExit();
        locks.close();
    }
}

const entry = process.env.PIH_PI_ENTRY;
if (!entry) throw new Error("Set PIH_PI_ENTRY to the Pi package dist/index.js");
startCompileCache(entry);
await launch(await loadPi(entry), process.argv.slice(2));
// Keep Pi's status and mark an implicit success before Node runs exit handlers.
process.exitCode ??= 0;
