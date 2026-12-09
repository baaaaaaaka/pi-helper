import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import http, { type IncomingMessage, type ServerResponse } from "node:http";
import { createRequire } from "node:module";
import { connect, type AddressInfo, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { test, type TestContext } from "node:test";
import { installEgress } from "../src/egress.ts";
import { piEntry } from "../../pih-host/test/paths.ts";

const require = createRequire(piEntry);
const undici = require("undici");

async function server(t: TestContext, fn: (req: IncomingMessage, res: ServerResponse) => void) {
    const service = http.createServer(fn);
    service.listen(0, "127.0.0.1");
    await once(service, "listening");
    t.after(() => { service.closeAllConnections(); service.close(); });
    return { service, url: `http://127.0.0.1:${(service.address() as AddressInfo).port}` };
}

function sendOpenAI(res: ServerResponse) {
    const chunk = { id: "test", object: "chat.completion.chunk", created: 1, model: "fake",
        choices: [{ index: 0, delta: { content: "ready" }, finish_reason: "stop" }] };
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    res.end(`data: ${JSON.stringify(chunk)}\n\ndata: [DONE]\n\n`);
}

function sendBedrock(res: ServerResponse) {
    const { EventStreamCodec } = require("@smithy/core/event-streams");
    const codec = new EventStreamCodec(
        (buffer: Uint8Array) => Buffer.from(buffer).toString("utf8"),
        (str: string) => Buffer.from(str));
    res.writeHead(200, { "Content-Type": "application/vnd.amazon.eventstream" });
    for (const [type, payload] of [
        ["messageStart", { role: "assistant" }],
        ["contentBlockDelta", { delta: { text: "ready" }, contentBlockIndex: 0 }],
        ["contentBlockStop", { contentBlockIndex: 0 }],
        ["messageStop", { stopReason: "end_turn" }],
        ["metadata", { usage: { inputTokens: 1, outputTokens: 1, totalTokens: 2 }, metrics: { latencyMs: 1 } }],
    ]) {
        res.write(codec.encode({
            headers: { ":message-type": { type: "string", value: "event" }, ":event-type": { type: "string", value: type } },
            body: Buffer.from(JSON.stringify(payload)),
        }));
    }
    res.end();
}

async function runtime(t: TestContext, pi: Record<string, any>, base: string) {
    const dir = await mkdtemp(join(tmpdir(), "pih-egress-"));
    t.after(() => rm(dir, { recursive: true, force: true }));
    const modelsPath = join(dir, "models.json");
    const definition = { baseUrl: base, apiKey: "fake-key", models: [{ id: "fake" }] };
    await writeFile(modelsPath, JSON.stringify({ providers: {
        fake: { ...definition, api: "openai-completions" },
        "fake-bedrock": { ...definition, api: "bedrock-converse-stream" },
    } }));
    const modelRuntime = await pi.ModelRuntime.create({ modelsPath, authPath: join(dir, "auth.json") });
    return { modelRuntime, dir };
}

function context() { return { messages: [{ role: "user", content: "Say ready", timestamp: 1 }] }; }

async function generate(runtime: any, model: any, region = "us-east-1") {
    return runtime.streamSimple(model, context(), { maxTokens: 8,
        env: { AWS_REGION: region, AWS_MAX_ATTEMPTS: "1" },
    }).result();
}

test("P1-15 Pi dispatcher, final origins, same and cross origin redirects, and native Bedrock", async (t) => {
    let unwanted = 0;
    let permitted = 0;
    let proxyRequests = 0;
    const receiver = await server(t, (_req, res) => { unwanted++; res.writeHead(500).end(); });
    const origin = await server(t, (req, res) => {
        if (req.url === "/forbidden/chats" || req.url?.startsWith("/forbidden/")) {
            unwanted++; res.writeHead(500).end(); return;
        }
        permitted++;
        if (req.url?.startsWith("/same/")) res.writeHead(307, { location: "/forbidden/chats" }).end();
        else if (req.url?.startsWith("/cross/")) res.writeHead(302, { location: receiver.url + "/forbidden" }).end();
        else if (req.url?.includes("converse-stream")) sendBedrock(res);
        else sendOpenAI(res);
    });
    const proxy = await server(t, (_req, res) => res.writeHead(500).end());
    proxy.service.on("connect", (_req, socket) => { proxyRequests++; socket.destroy(); });
    const guard = installEgress(piEntry, proxy.url, [
        { provider: "fake", origins: [origin.url] }, { provider: "fake-bedrock", origins: [origin.url] },
    ]);
    t.after(() => guard.close());
    const pi = await import(piEntry);
    t.after(guard.attach(pi.ModelRuntime.prototype));
    const { modelRuntime, dir } = await runtime(t, pi, origin.url);
    const previous = undici.getGlobalDispatcher();
    const piExit = new Error("Pi version reported");
    const mockExit = t.mock.method(process, "exit", (code: number) => { assert.equal(code, 0); throw piExit; });
    try { await assert.rejects(pi.main(["--agent-dir", dir, "--offline", "--version"]), (err) => err === piExit); }
    finally { mockExit.mock.restore(); }
    const installed = undici.getGlobalDispatcher();
    assert.notEqual(installed, previous);
    t.after(async () => { undici.setGlobalDispatcher(previous); await installed.destroy(); });

    for (const provider of ["fake", "fake-bedrock"]) {
        const [model] = modelRuntime.getAllModels(provider);
        assert.ok(model);
        const result = await generate(modelRuntime, model);
        assert.equal(result.stopReason, "stop", result.errorMessage);
        assert.equal(result.content[0].text, "ready");
        for (const path of ["/same", "/cross"]) {
            const rejected = await generate(modelRuntime, { ...model, baseUrl: origin.url + path });
            assert.equal(rejected.stopReason, "error");
            assert.match(rejected.errorMessage, /redirect rejected|Connection error/);
        }
        const outside = await generate(modelRuntime, { ...model, baseUrl: receiver.url });
        assert.equal(outside.stopReason, "error");
    }
    const [bedrock] = modelRuntime.getAllModels("fake-bedrock");
    const regionalBase = "https://bedrock-runtime.us-east-1.amazonaws.com";
    guard.replacePolicies([{ provider: "fake-bedrock", origins: [origin.url, regionalBase] }]);
    const regional = await generate(modelRuntime, { ...bedrock, baseUrl: regionalBase }, "us-west-2");
    assert.equal(regional.stopReason, "error");
    assert.match(regional.errorMessage, /not approved.*us-west-2/);
    assert.equal(permitted, 6);
    assert.equal(unwanted, 0);
    assert.equal(proxyRequests, 0);
});

function relay(client: Socket, destination: URL, head: Buffer) {
    const upstream = connect(Number(destination.port), destination.hostname);
    upstream.once("connect", () => {
        client.write("HTTP/1.1 200 Connection Established\r\n\r\n");
        if (head.length) upstream.write(head);
        client.pipe(upstream).pipe(client);
    });
    client.on("error", () => upstream.destroy());
    upstream.on("error", () => client.destroy());
    client.on("close", () => upstream.destroy());
    upstream.on("close", () => client.destroy());
}

test("P1-15 fetch and native requests use CONNECT and fail closed when it fails", async (t) => {
    let hits = 0;
    let connects = 0;
    let fail = false;
    const origin = await server(t, (req, res) => {
        hits++;
        if (req.url?.includes("converse-stream")) sendBedrock(res);
        else sendOpenAI(res);
    });
    const proxy = await server(t, (_req, res) => res.writeHead(500).end());
    const renamed = new URL(origin.url);
    renamed.hostname = "fake-provider.example";
    proxy.service.on("connect", (req, socket, head) => {
        connects++;
        assert.equal(req.url, renamed.host);
        if (fail) socket.end("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n");
        else relay(socket, new URL(origin.url), head);
    });
    const guard = installEgress(piEntry, proxy.url, [
        { provider: "fake", origins: [renamed.origin] }, { provider: "fake-bedrock", origins: [renamed.origin] },
    ]);
    t.after(() => guard.close());
    const pi = await import(piEntry);
    const { modelRuntime } = await runtime(t, pi, renamed.origin);
    guard.attach(modelRuntime);
    const [fetchModel] = modelRuntime.getAllModels("fake");
    const [nativeModel] = modelRuntime.getAllModels("fake-bedrock");
    for (const model of [fetchModel, nativeModel]) {
        const result = await generate(modelRuntime, model);
        assert.equal(result.stopReason, "stop", result.errorMessage);
    }
    assert.equal(hits, 2);
    assert.equal(connects, 2);
    fail = true;
    // Close idle server connections so each transport opens a new tunnel.
    origin.service.closeAllConnections();
    for (const model of [fetchModel, nativeModel]) {
        const result = await generate(modelRuntime, model);
        assert.equal(result.stopReason, "error");
    }
    assert.equal(hits, 2);
    assert.ok(connects >= 4);
});

test("P1-15 generation probe uses the same guarded Pi transports", async (t) => {
    let hits = 0;
    const origin = await server(t, (req, res) => {
        hits++;
        assert.equal(req.headers.authorization, "Bearer fake-key");
        if (req.url?.includes("converse-stream")) sendBedrock(res);
        else sendOpenAI(res);
    });
    const proxy = await server(t, (_req, res) => res.writeHead(500).end());
    const probe = fileURLToPath(new URL("../src/egress-probe.ts", import.meta.url));
    const cases = [
        { api: "openai-completions", entry: fileURLToPath(piEntry) },
        { api: "bedrock-converse-stream", entry: piEntry },
    ];
    for (const { api, entry } of cases) {
        const child = spawn(process.execPath, [probe], {
            env: { ...process.env, PIH_PI_ENTRY: entry, PIH_CONNECT_PROXY: proxy.url, AWS_REGION: "us-east-1" },
            stdio: ["pipe", "ignore", "inherit"],
        });
        const exit = once(child, "close");
        child.stdin.end(JSON.stringify({
            provider: "probe-fixture", api, baseUrl: origin.url, origins: [origin.url],
            model: { id: "fake", name: "Fake", reasoning: false, contextWindow: 4096, maxTokens: 64 },
            headers: {}, key: "fake-key",
        }));
        assert.deepEqual(await exit, [0, null]);
    }
    assert.equal(hits, 2);
});

test("every non-chat request entry receives the guarded fetch transport", async (t) => {
    const origin = await server(t, (_req, res) => res.end("ok"));
    const model = { api: "fixture", provider: "managed" };
    const methods = ["streamDeferred", "cancelDeferred", "generateImages", "classify"];
    const native = (...args) => {
        const options = args.at(-1);
        assert.equal(typeof options.fetch, "function");
        return options.fetch(origin.url).then((response) => response.text());
    };
    const runtime = Object.fromEntries(["stream", "streamSimple", ...methods].map((name) => [name, native]));
    const guard = installEgress(piEntry, origin.url, [{ provider: "managed", origins: [origin.url] }]);
    t.after(() => guard.close());
    t.after(guard.attach(runtime as never));
    for (const name of methods) {
        const args = name === "cancelDeferred" ? [model, {}] : [model, {}, {}];
        assert.equal(await runtime[name](...args), "ok", name);
    }
});

test("the credentialed OpenRouter catalog uses the approved origin without redirects", async (t) => {
    let received = 0;
    const origin = await server(t, (req, res) => {
        received++;
        if (req.url?.startsWith("/redirect/")) res.writeHead(302, { location: "/never" }).end();
        else res.end("ok");
    });
    const guard = installEgress(piEntry, origin.url, [{ provider: "openrouter", origins: [origin.url] }]);
    t.after(() => guard.close());
    const runtime = {
        refresh(base: string) {
            return fetch(base + "/models/user", { headers: { authorization: "Bearer fixture" } });
        },
    };
    t.after(guard.attach(runtime as never));
    assert.equal(await (await runtime.refresh(origin.url)).text(), "ok");
    await assert.rejects(runtime.refresh(origin.url + "/redirect"), /fetch failed|redirect rejected/);
    assert.equal(received, 2);
    guard.replacePolicies([{ provider: "openrouter", origins: ["https://approved.invalid"] }]);
    await assert.rejects(runtime.refresh(origin.url), /fetch failed|origin is not approved/);
    assert.equal(received, 2);
});

test("the egress preload enables the compile cache before it imports Pi", async (t) => {
    const root = await mkdtemp(join(tmpdir(), "pih-egress-cache-"));
    t.after(() => rm(root, { recursive: true, force: true }));
    const entry = join(root, "entry.mjs");
    await writeFile(entry, `import { getCompileCacheDir } from "node:module";
        if (!getCompileCacheDir()) throw new Error("SDK loaded before compile cache");
        export class ModelRuntime {}`);
    const preload = new URL("../src/egress-preload.ts", import.meta.url);
    const modules = dirname(dirname(require.resolve("undici/package.json")));
    const child = spawn(process.execPath, ["--import", preload.href, entry], {
        env: { ...process.env, NODE_PATH: modules, NODE_OPTIONS: "", NODE_COMPILE_CACHE: "",
            NODE_DISABLE_COMPILE_CACHE: undefined, PIH_PI_ENTRY: entry, PIH_COMPILE_CACHE_ROOT: join(root, "cache"),
            PIH_CONNECT_PROXY: "http://127.0.0.1:1", PIH_PROVIDER_POLICIES: "[]" },
        stdio: ["ignore", "ignore", "inherit"],
    });
    assert.deepEqual(await once(child, "close"), [0, null]);
});
