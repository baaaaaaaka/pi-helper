import { randomUUID } from "node:crypto";
import { join, resolve } from "node:path";
import { homedir, hostname } from "node:os";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { createHost } from "./host.ts";
import { listen } from "./socket.ts";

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
    process.chdir(cwd);
    const identity = processIdentity(process.env.PIH_HOST_ID || hostname(), process.pid);
    let server: Awaited<ReturnType<typeof listen>> | undefined;
    const host = await createHost({
        ...identity, piEntry, cwd, agentDir, sessionRoot, sessionFile, stateDir, restore,
        now: Date.now, nonce: randomUUID,
        report(event) {
            if (event.type === "fault") console.error(event.message);
            server?.broadcast(event);
        },
    });
    try {
        server = await listen(socketPath, token, host, (flushed) => {
            void Promise.all([flushed, host.close()]).then(() => server!.close()).then(
                () => process.exit(0),
                (error) => { console.error(error); process.exit(1); },
            );
        });
        host.consumeCheckpoint();
        if (process.env.PIH_HOST_READY === "1") process.stdout.write("\nPIH_HOST_READY\n");
    } catch (error) {
        await Promise.all([server?.close(), host.close()]);
        throw error;
    }
}

await main();
