import { pathToFileURL } from "node:url";
import { installEgress } from "./egress.ts";

const MAX_PROBE_BYTES = 2 << 20;
const MAX_PROBE_TOKENS = 8;

interface ProbeModel {
    provider: string;
    api: string;
    baseUrl: string;
    origins: string[];
    model: { id: string; baseUrl?: string; api?: string; requiresProxy?: boolean; compat?: Record<string, unknown>; [field: string]: unknown };
    key: string;
    headers: Record<string, string>;
    compat?: Record<string, unknown>;
    authHeader?: boolean;
}

async function readProbe(): Promise<ProbeModel> {
    let size = 0;
    const chunks: Buffer[] = [];
    for await (const value of process.stdin) {
        const chunk = Buffer.from(value);
        size += chunk.length;
        if (size > MAX_PROBE_BYTES) throw new Error("Provider generation probe input is too large");
        chunks.push(chunk);
    }
    return JSON.parse(Buffer.concat(chunks).toString("utf8"));
}

const emptyCredentials = () => ({
    read: async () => undefined,
    list: async () => [],
    modify: async () => { throw new Error("Provider probe credential store is read-only"); },
    delete: async () => { throw new Error("Provider probe credential store is read-only"); },
});

async function generate(target: ProbeModel, entry: string, proxy: string) {
    const guard = installEgress(entry, proxy, [{ provider: target.provider, origins: target.origins }]);
    try {
        const pi = await import(pathToFileURL(entry).href);
        const runtime = await pi.ModelRuntime.create({
            modelsPath: null, credentials: emptyCredentials(), refreshOnCreate: false,
        });
        const detach = guard.attach(runtime);
        try {
            await generateWithRuntime(runtime, target);
        } finally {
            detach();
        }
    } finally {
        await guard.close();
    }
}

async function generateWithRuntime(runtime: any, target: ProbeModel) {
    const { requiresProxy, ...model } = target.model;
    runtime.registerProvider(target.provider, {
        api: target.api, baseUrl: target.baseUrl,
        models: [{
            name: model.id, input: ["text"], cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
            ...model, compat: { ...target.compat, ...model.compat },
        }],
    });
    const selected = runtime.getAllModels(target.provider).find((entry: { id: string }) => entry.id === model.id);
    if (!selected) throw new Error("Provider probe model is unavailable");
    const headers = { ...target.headers };
    if (target.authHeader) headers.Authorization = `Bearer ${target.key}`;
    const result = await runtime.streamSimple(selected, {
        messages: [{ role: "user", content: "Reply with OK.", timestamp: Date.now() }],
    }, { apiKey: target.key, headers, maxTokens: MAX_PROBE_TOKENS, env: { AWS_MAX_ATTEMPTS: "1" } }).result();
    if (result.stopReason === "error" || result.stopReason === "aborted") throw new Error("Provider rejected probe");
}

const { PIH_PI_ENTRY, PIH_CONNECT_PROXY } = process.env;
if (!PIH_PI_ENTRY || !PIH_CONNECT_PROXY) throw new Error("Provider generation probe requires the Pi entry and local CONNECT proxy");
try {
    await generate(await readProbe(), PIH_PI_ENTRY, PIH_CONNECT_PROXY);
} catch {
    // A provider may include sensitive header values in the response.
    console.error("Provider generation probe failed");
    process.exitCode = 1;
}
