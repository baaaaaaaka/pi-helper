import { randomUUID } from "node:crypto";
import { dirname } from "node:path";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { createHost } from "../src/host.ts";
import { piEntry } from "./paths.ts";

const [cwd, agentDir, path] = process.argv.slice(2);
const host = await createHost({
    ...processIdentity("pih-test", process.pid), now: Date.now, nonce: randomUUID,
    piEntry, agentDir, cwd, sessionRoot: dirname(path), sessionFile: path,
    report(event) { process.send?.(event); },
});
process.send?.({ type: "ready", target: host.target });
process.once("message", () => {
    void host.command({ id: "start", type: "deliver", target: host.target, inputId: "turn-100", text: "before crash" },
        () => false).catch((error) => {
        console.error(error);
        process.exitCode = 1;
    });
});
process.on("disconnect", () => { void host.close().catch((error) => console.error(error)); });
