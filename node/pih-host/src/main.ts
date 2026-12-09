import { randomUUID } from "node:crypto";
import { unlinkSync } from "node:fs";
import { join, resolve } from "node:path";
import { homedir, hostname } from "node:os";
import { startCompileCache } from "../../pih-control/src/compile-cache.mjs";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { piEntryURL } from "../../pih-control/src/pi-entry.ts";
import { createHost } from "./host.ts";
import { listen } from "./socket.ts";

const WRITER_BUSY = 73;
const NODE_UNAVAILABLE = 74;
const CACHE_FLUSH_DELAY = 2_000;

async function main() {
    const [socketPath, cwd, sessionRoot, ...args] = process.argv.slice(2);
    const restore = args.at(-1) === "--restore";
    if (restore) args.pop();
    const [sessionFile] = args;
    const token = process.env.PIH_HOST_TOKEN;
    const piEntry = process.env.PIH_PI_ENTRY;
    const agentDir = process.env.PI_CODING_AGENT_DIR;
    const stateDir = process.env.PIH_STATE_DIR || join(process.env.XDG_STATE_HOME || join(homedir(), ".local", "state"), "pih");
    if (!socketPath || !cwd || !sessionRoot || !token || !piEntry || !agentDir || args.length > 1) {
        throw new Error("Usage: node main.ts <socket> <cwd> <session-root> [session-file] [--restore] with PIH_HOST_TOKEN, PIH_PI_ENTRY and PI_CODING_AGENT_DIR");
    }
    if (![socketPath, cwd, sessionRoot, agentDir, stateDir, ...(sessionFile ? [sessionFile] : [])].every((path) => resolve(path) === path)) {
        throw new Error("Host paths must be absolute and normalized");
    }
    let flushCache = startCompileCache(piEntry);
    const entry = piEntryURL(piEntry).href;
    process.chdir(cwd);
    let managedProviders: readonly string[] = [];
    if (process.env.PIH_PROVIDER_POLICIES) {
        const preload = await import("../../pih-control/src/egress-preload.ts");
        flushCache ??= preload.flushCompileCache;
        managedProviders = preload.managedProviders;
    }
    const identity = processIdentity(process.env.PIH_HOST_ID || hostname(), process.pid);
    let server: Awaited<ReturnType<typeof listen>> | undefined;
    try {
        const host = await createHost({
            ...identity, piEntry: entry, cwd, agentDir, sessionRoot, sessionFile, stateDir, restore, managedProviders,
            now: Date.now, nonce: randomUUID,
            onQuit: () => retireSocket(socketPath),
            async onInteractive(interactive) {
                server = await listen(socketPath, token, interactive, (flushed) => {
                    void Promise.all([flushed, interactive.close()]).then(() => server!.close()).then(
                        () => process.exit(0),
                        (error) => { console.error(error); process.exit(1); },
                    );
                });
                if (process.env.PIH_HOST_READY === "1") process.stdout.write("\nPIH_HOST_READY\n");
            },
            report(event) {
                if (event.type === "fault") console.error(event.message);
                server?.broadcast(event);
            },
        });
        host.consumeCheckpoint();
        // Keep cache writes outside the attach startup window.
        if (flushCache) setTimeout(flushCache, CACHE_FLUSH_DELAY).unref();
    } catch (error) {
        await server?.close();
        throw error;
    }
}

function retireSocket(path: string) {
    try {
        // The terminal can return before Pi finishes disposing its runtime.
        unlinkSync(path);
    } catch (error) {
        if ((error as NodeJS.ErrnoException)?.code !== "ENOENT") console.error(error);
    }
}

try {
    await main();
} catch (error) {
    // The launcher of this child receives its exit status even before the socket exists.
    if ((error as NodeJS.ErrnoException)?.code === "EBUSY") process.exitCode = WRITER_BUSY;
    else if (error instanceof Error && error.message === "/usr/bin/env: 'node': No such file or directory") {
        process.exitCode = NODE_UNAVAILABLE;
    } else throw error;
}
