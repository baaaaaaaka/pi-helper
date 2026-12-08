import { randomUUID } from "node:crypto";
import { createHost } from "../../../../node/pih-host/src/host.ts";
import { listen } from "../../../../node/pih-host/src/socket.ts";
import { processIdentity } from "../../../../node/pih-control/src/identity.ts";

const [socket, cwd, sessionRoot, agentDir, sessionFile] = process.argv.slice(2);
const token = process.env.PIH_HOST_TOKEN!;
process.chdir(cwd);
let server: Awaited<ReturnType<typeof listen>> | undefined;
const host = await createHost({
    ...processIdentity("m07b-fixture", process.pid),
    piEntry: process.env.PIH_PI_ENTRY!, agentDir, cwd, sessionRoot,
    sessionFile, now: Date.now, nonce: randomUUID,
    report(event) {
        if (event.type === "fault") console.error(event.message);
        server?.broadcast(event);
    },
});
server = await listen(socket, token, host);
process.stdout.write(JSON.stringify(host.target) + "\n");
