import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { once } from "node:events";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { DEADLINE } from "../../pih-host/test/fixture.ts";
import { appears, capture, fixture, start, transcript } from "./fixture.ts";

test("an actual pih-host lease redirects to the configured pih open command", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    const root = dirname(f.path);
    const socket = join(f.root, "host.sock");
    await mkdir(root, { recursive: true });
    await writeFile(f.path, transcript(f.cwd, randomUUID()));
    const entry = fileURLToPath(new URL("../../pih-host/src/main.ts", import.meta.url));
    const host = spawn(process.execPath, ["--memory-reducer-gc-count=1", entry, socket, f.cwd, root, f.path], {
        cwd: f.cwd, env: { ...process.env, PIH_HOST_TOKEN: "test-only" }, stdio: ["ignore", "ignore", "inherit"],
    });
    const stopped = once(host, "exit");
    f.cleanup(async () => {
        if (host.exitCode === null && host.signalCode === null) host.kill("SIGKILL");
        await stopped;
    });
    await Promise.race([appears(f, socket), stopped.then(([code]) => {
        throw new Error("Host exited before listening: " + code);
    })]);
    const original = await readFile(f.path, "utf8");
    const bin = join(f.root, "fake-pih");
    await writeFile(bin, "#!/bin/sh\nprintf '%s\\n' \"$@\"\nexit 39\n", { mode: 0o700 });
    const forwarded = await capture(start(f, ["--session", f.path, "--name", "blocked"], { PIH_OPEN_BIN: bin }));
    assert.equal(forwarded.code, 39, forwarded.stderr);
    assert.equal(forwarded.stdout, "open\n" + f.path + "\n");
    assert.equal(await readFile(f.path, "utf8"), original);
});
