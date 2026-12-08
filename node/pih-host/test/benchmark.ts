import { randomUUID } from "node:crypto";
import { dirname } from "node:path";
import { performance } from "node:perf_hooks";
import { test } from "node:test";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { createHost } from "../src/host.ts";
import { DEADLINE, fixture } from "./fixture.ts";
import { piEntry } from "./paths.ts";

const SUBMISSIONS = 64;
const PERCENTILE = 0.95;
const NO_TERMINAL = () => false;

test("P1-4 measure admission during a paused Pi tool", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const tool = Promise.withResolvers<void>();
    const release = Promise.withResolvers<void>();
    const host = await createHost({
        ...processIdentity("pih-test", process.pid), now: Date.now, nonce: randomUUID,
        piEntry, cwd: f.cwd, agentDir: f.agentDir,
        sessionRoot: dirname(f.path), sessionFile: f.path, report() {},
        extensionFactories: [(pi) => {
            pi.on("tool_call", async () => {
                tool.resolve();
                await release.promise;
            });
        }],
    });
    f.cleanup(async () => { release.resolve(); await host.close(); });
    await f.command({ op: "reply", tool: "read", arguments: '{"path":"AGENTS.md"}' });
    await host.command({ type: "deliver", id: "start", inputId: "turn-1", text: "start", target: host.target }, NO_TERMINAL);
    await tool.promise;
    const readings: number[] = [];
    for (let n = 0; n < SUBMISSIONS; n++) {
        const inputId = "turn-" + (n + 2);
        const before = performance.now();
        await host.command({ type: "deliver", id: inputId, inputId, text: "queued",
            target: host.target, mode: "follow_up" }, NO_TERMINAL);
        readings.push(performance.now() - before);
    }
    readings.sort((a, b) => a - b);
    const p95 = readings[Math.ceil(SUBMISSIONS * PERCENTILE) - 1];
    t.diagnostic("Admission p95 " + p95.toFixed(3) + " ms. Process max RSS " + process.resourceUsage().maxRSS + " KiB.");
    const cancel = host.command({ type: "cancel", id: "stop", selector: "all", target: host.target }, NO_TERMINAL);
    release.resolve();
    await cancel;
});
