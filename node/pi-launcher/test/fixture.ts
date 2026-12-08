import { randomUUID } from "node:crypto";
import { dirname } from "node:path";
import { watch } from "node:fs";
import { access } from "node:fs/promises";
import { processIdentity } from "../../pih-control/src/identity.ts";
import { createSessionLeases } from "../../pih-control/src/session-lease.ts";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";
import { fixture, pi } from "../../pih-host/test/fixture.ts";

export { fixture, pi };
export const { parseArgs } = pi;

export const launcher = fileURLToPath(new URL("../src/main.ts", import.meta.url));

export function start(f, args: string[], env: NodeJS.ProcessEnv = {}, entry = launcher) {
    const child = spawn(process.execPath, [entry, "--agent-dir", f.agentDir, ...args], {
        cwd: f.cwd, env: { ...process.env, ...env }, stdio: ["pipe", "pipe", "pipe"],
    });
    const decision = once(child, "close");
    f.cleanup(async () => {
        if (child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
        await decision;
    });
    return { child, decision };
}

export function rpc(f, args: string[], env?: NodeJS.ProcessEnv) {
    const io = start(f, ["--mode", "rpc", ...args], env);
    const lines = createInterface({ input: io.child.stdout, crlfDelay: Infinity });
    const events = lines[Symbol.asyncIterator]();
    let nextId = 0;
    const read = async (match: (event: any) => boolean) => {
        const maxEvents = 1024;
        for (let i = 0; i < maxEvents; i++) {
            const event = await events.next();
            if (event.done) throw new Error("Pi RPC ended before the expected event");
            const body = JSON.parse(event.value);
            if (match(body)) return body;
        }
        throw new Error("Pi RPC event limit exceeded");
    };
    const send = async (type: string, args = {}) => {
        const id = String(++nextId);
        io.child.stdin.write(JSON.stringify({ type, id, ...args }) + "\n");
        return await read((event) => event.type === "response" && event.id === id);
    };
    return { ...io, read, send };
}

export type Fixture = Awaited<ReturnType<typeof fixture>>;

export async function capture(io: ReturnType<typeof start>) {
    let stdout = "";
    let stderr = "";
    const max = 1024 * 1024;
    io.child.stdout.setEncoding("utf8").on("data", (chunk) => { stdout = (stdout + chunk).slice(-max); });
    io.child.stderr.setEncoding("utf8").on("data", (chunk) => { stderr = (stderr + chunk).slice(-max); });
    io.child.stdin.end();
    const [code] = await io.decision;
    return { code, stdout, stderr };
}

export function screen(f: Fixture, args: string[]) {
    const child = spawn(process.env.PIH_TEST_PTY!, [process.execPath, launcher, "--agent-dir", f.agentDir, ...args], {
        cwd: f.cwd, env: { ...process.env, TERM: "xterm-256color" }, stdio: ["pipe", "pipe", "pipe"],
    });
    const done = once(child, "close");
    f.cleanup(async () => {
        if (child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
        await done;
    });
    let text = "";
    const maxScreen = 1024 * 1024;
    child.stdout.setEncoding("utf8").on("data", (chunk) => { text = (text + chunk).slice(-maxScreen); });
    function waitFor(expected: string) {
        return new Promise<void>((resolve, reject) => {
            const stop = () => {
                child.stdout.off("data", check);
                child.off("close", ended);
            };
            const check = () => {
                if (!text.includes(expected)) return;
                stop();
                resolve();
            };
            const ended = () => {
                stop();
                reject(new Error("Terminal exited before " + expected + ": " + text.slice(-8_192)));
            };
            child.stdout.on("data", check);
            child.on("close", ended);
            check();
            if (child.exitCode !== null) ended();
        });
    }
    return { child, done, waitFor, write: (keys: string) => child.stdin.write(keys), text: () => text };
}

const timestamp = "2026-01-01T00:00:00.000Z";

export function transcript(cwd: string, id: string, version = 3, name = "original") {
    return [
        { type: "session", id, version, cwd, timestamp },
        { type: "message", id: "00000001", parentId: null, timestamp,
            message: { role: "user", content: [{ type: "text", text: "first user" }], timestamp: 0 } },
        { type: "session_info", id: "00000002", parentId: "00000001", timestamp, name },
    ].slice(0, version === 1 ? 2 : 3).map((entry) => JSON.stringify(entry)).join("\n") + "\n";
}

export function held(f, type: "id" | "path", key: string) {
    const options = { ...processIdentity("launcher-test", process.pid), nonce: randomUUID, now: () => 1 };
    return createSessionLeases(dirname(f.path), options).acquire(type, key);
}


export function appears(f: Fixture, path: string) {
    return new Promise<void>((resolve, reject) => {
        const changes = watch(dirname(path));
        f.cleanup(async () => changes.close());
        const check = async () => {
            try {
                await access(path);
                changes.close();
                resolve();
            } catch (error) {
                if (error.code === "ENOENT") return;
                changes.close();
                reject(error);
            }
        };
        changes.on("change", check);
        changes.once("error", reject);
        void check();
    });
}
