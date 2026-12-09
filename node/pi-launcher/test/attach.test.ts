import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { once } from "node:events";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { createConnection } from "node:net";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { Frames, encodeFrame } from "../../pih-host/src/protocol.ts";
import { DEADLINE } from "../../pih-host/test/fixture.ts";
import { capture, fixture, start, transcript } from "./fixture.ts";

const HOST_READY_LINE = "\nPIH_HOST_READY\n";

async function startHost(f: Awaited<ReturnType<typeof fixture>>, env: NodeJS.ProcessEnv = {}) {
    const root = dirname(f.path);
    const socket = join(f.root, "host.sock");
    await mkdir(root, { recursive: true });
    await writeFile(f.path, transcript(f.cwd, randomUUID()));
    const entry = fileURLToPath(new URL("../../pih-host/src/main.ts", import.meta.url));
    const host = spawn(process.execPath, ["--memory-reducer-gc-count=1", entry, socket, f.cwd, root, f.path], {
        cwd: f.cwd,
        env: { ...process.env, ...env, PIH_HOST_TOKEN: "test-only", PIH_HOST_READY: "1" },
        stdio: ["ignore", "pipe", "inherit"],
    });
    const stopped = once(host, "close");
    f.cleanup(async () => {
        if (host.exitCode === null && host.signalCode === null) host.kill("SIGKILL");
        await stopped;
    });
    const ready = new Promise<void>((resolve) => {
        let tail = "";
        function scan(chunk: string) {
            const output = tail + chunk;
            if (output.includes(HOST_READY_LINE)) {
                host.stdout.off("data", scan);
                resolve();
                return;
            }
            tail = output.slice(-(HOST_READY_LINE.length - 1));
        }
        host.stdout.setEncoding("utf8").on("data", scan);
    });
    await Promise.race([ready, stopped.then(([code, signal]) => {
        throw new Error("Host exited before listening: " + (signal ?? code));
    })]);
    return socket;
}

test("an actual pih-host lease redirects to the configured pih open command", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await startHost(f);
    const original = await readFile(f.path, "utf8");
    const bin = join(f.root, "fake-pih");
    await writeFile(bin, "#!/bin/sh\nprintf '%s\\n' \"$@\"\nexit 39\n", { mode: 0o700 });
    const forwarded = await capture(start(f, ["--session", f.path, "--name", "blocked"], { PIH_OPEN_BIN: bin }));
    assert.equal(forwarded.code, 39, forwarded.stderr);
    assert.equal(forwarded.stdout, "open\n" + f.path + "\n");
    assert.equal(await readFile(f.path, "utf8"), original);
});

test("the host startup applies configured provider origin restrictions", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await f.command({ op: "reply", text: "unrestricted" });
    const socket = await startHost(f, {
        PIH_CONNECT_PROXY: "http://127.0.0.1:2",
        PIH_PROVIDER_POLICIES: JSON.stringify([{ provider: "fake", origins: ["https://approved.invalid"] }]),
    });
    const client = createConnection(socket);
    f.cleanup(async () => { client.destroy(); });
    const finished = new Promise<void>((resolve, reject) => {
        const frames = new Frames((event: any) => {
            if (event.id === "hello" && event.result) {
                client.write(encodeFrame({
                    id: "deliver", type: "deliver", target: event.result.target, inputId: "guarded", text: "probe",
                }));
            } else if (event.type === "run_end" && event.runId === "guarded") {
                if (event.outcome === "error") resolve();
                else reject(new Error("Unexpected run result " + JSON.stringify(event)));
            } else if (event.error && event.type === "response") reject(new Error(event.error));
        });
        client.on("data", (data) => frames.push(data));
        client.once("error", reject);
        client.once("close", () => reject(new Error("Host closed the connection before completing the run")));
    });
    client.write(encodeFrame({ id: "hello", type: "hello", token: "test-only" }));
    await finished;
});
