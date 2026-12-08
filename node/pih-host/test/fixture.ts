import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { once } from "node:events";
import { access, mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { promisify } from "node:util";

const exec = promisify(execFile);
const MAX_NATIVE_OUTPUT = 1024 * 1024;
export const DEADLINE = 20_000;
export const pi = await import(process.env.PIH_PI_ENTRY!);

export async function fixture(t) {
    if (!process.env.TMPDIR) throw new Error("Run the probe in an isolated container with TMPDIR set");
    const root = await mkdtemp(join(process.env.TMPDIR, "m09-"));
    const disposers: (() => Promise<unknown>)[] = [];
    const child = spawn(process.env.PIH_FAKE_MODEL!, [], { stdio: ["pipe", "pipe", "inherit"] });
    const done = once(child, "exit");
    t.after(async () => {
        try {
            for (const dispose of disposers.reverse()) await dispose();
        } finally {
            child.stdin.end();
            await done;
            await rm(root, { recursive: true, force: true });
        }
    });
    const lines = createInterface({ input: child.stdout, crlfDelay: Infinity });
    const iterator = lines[Symbol.asyncIterator]();
    const receive = async () => {
        const next = await iterator.next();
        assert.equal(next.done, false, "fake model exited");
        return JSON.parse(next.value);
    };
    const { url } = await receive();
    const agentDir = join(root, "agent");
    const cwd = join(root, "project");
    await mkdir(join(cwd, ".pi", "extensions"), { recursive: true });
    await mkdir(agentDir);
    await writeFile(join(agentDir, "models.json"), JSON.stringify({
        providers: { fake: { baseUrl: url, api: "openai-completions", apiKey: "fixture",
            models: [{ id: "probe", name: "Probe", reasoning: true, input: ["text", "image"] }] } },
    }));
    await writeFile(join(agentDir, "settings.json"), JSON.stringify({
        defaultProvider: "fake", defaultModel: "probe", defaultThinkingLevel: "low",
        retry: { enabled: false }, tuiMode: "fullscreen",
    }));
    process.env.PI_CODING_AGENT_DIR = agentDir;
    const command = async (q) => {
        child.stdin.write(JSON.stringify(q) + "\n");
        return await receive();
    };
    const cleanup = (dispose: () => Promise<unknown>) => disposers.push(dispose);
    return { cwd, root, agentDir, command, cleanup, path: join(agentDir, "sessions", "probe.jsonl") };
}

export async function runtime(f, wrap = (manager) => manager, extensionFactories = []) {
    const exists = await access(f.path).then(() => true, (error) => {
        if (error.code === "ENOENT") return false;
        throw error;
    });
    return pi.createAgentSessionRuntime(async (options) => {
        const projectTrusted = new pi.ProjectTrustStore(f.agentDir).get(options.cwd) ?? true;
        const settingsManager = pi.SettingsManager.create(options.cwd, f.agentDir, { projectTrusted });
        const services = await pi.createAgentSessionServices({
            cwd: options.cwd, agentDir: f.agentDir, settingsManager,
            resourceLoaderOptions: { packageCommandOutput: "capture", extensionFactories },
        });
        const result = await pi.createAgentSessionFromServices({
            services, sessionManager: wrap(options.sessionManager), sessionStartEvent: options.sessionStartEvent,
        });
        return { ...result, services, diagnostics: [] };
    }, { cwd: f.cwd, agentDir: f.agentDir, sessionManager: pi.SessionManager.open(f.path, undefined, exists ? undefined : f.cwd) });
}

export function native(f, ...argv) {
    const result = exec(process.execPath, [process.env.PIH_PI_CLI!, "--offline", "--agent-dir", f.agentDir, ...argv],
        { cwd: f.cwd, timeout: DEADLINE, maxBuffer: MAX_NATIVE_OUTPUT });
    result.child.stdin.end();
    return result;
}
