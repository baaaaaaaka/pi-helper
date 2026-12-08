import { randomUUID } from "node:crypto";
import { resolve } from "node:path";
import { hostname } from "node:os";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { createHost } from "./host.ts";
import { listen } from "./socket.ts";

async function main() {
    const [socketPath, cwd, sessionRoot, sessionFile] = process.argv.slice(2);
    const token = process.env.PIH_HOST_TOKEN;
    const piEntry = process.env.PIH_PI_ENTRY;
    const agentDir = process.env.PI_CODING_AGENT_DIR;
    if (!socketPath || !cwd || !sessionRoot || !token || !piEntry || !agentDir) {
        throw new Error("Usage: node main.ts <socket> <cwd> <session-root> [session-file] with PIH_HOST_TOKEN, PIH_PI_ENTRY and PI_CODING_AGENT_DIR");
    }
    if (![socketPath, cwd, sessionRoot, agentDir, ...(sessionFile ? [sessionFile] : [])].every((path) => resolve(path) === path)) {
        throw new Error("Host paths must be absolute and normalized");
    }
    process.chdir(cwd);
    const identity = processIdentity(process.env.PIH_HOST_ID || hostname(), process.pid);
    let server: Awaited<ReturnType<typeof listen>> | undefined;
    const host = await createHost({
        ...identity, piEntry, cwd, agentDir, sessionRoot, sessionFile,
        now: Date.now, nonce: randomUUID,
        report(event) {
            if (event.type === "fault") console.error(event.message);
            server?.broadcast(event);
        },
    });
    try {
        server = await listen(socketPath, token, host);
    } catch (error) {
        await host.close();
        throw error;
    }
}

await main();
