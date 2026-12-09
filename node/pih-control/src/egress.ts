import { AsyncLocalStorage } from "node:async_hooks";
import http, { type ClientRequest, type IncomingMessage, type RequestOptions } from "node:http";
import https from "node:https";
import { createRequire, syncBuiltinESMExports } from "node:module";
import { urlToHttpOptions } from "node:url";

const MAX_PROVIDERS = 256;
const MAX_ORIGINS = 32;

export interface ProviderPolicy {
    provider: string;
    origins: string[];
}

interface Model {
    api: string;
    provider: string;
}

interface RequestTransforms {
    env?: Record<string, string>;
    transport?: string;
    fetch?: typeof globalThis.fetch;
}

type Stream = (model: Model, context: unknown, options?: RequestTransforms) => unknown;
const REQUEST_METHODS = ["stream", "streamSimple", "streamDeferred", "cancelDeferred", "generateImages", "classify"] as const;
type Runtime = Partial<Record<(typeof REQUEST_METHODS)[number], Stream>> & { refresh?: (...args: unknown[]) => unknown };
type Scope = { origins: ReadonlySet<string> | undefined };
type NativeRequest = typeof http.request;

function approvedOrigin(value: string | URL, origins: Scope["origins"]): URL {
    const url = new URL(value);
    if (!["http:", "https:"].includes(url.protocol) || url.username || url.password) {
        throw new Error("Invalid provider request URL");
    }
    if (origins && !origins.has(url.origin)) throw new Error(`Provider origin is not approved: ${url.origin}`);
    return url;
}

function policiesByProvider(policies: ProviderPolicy[]) {
    if (!Array.isArray(policies) || policies.length > MAX_PROVIDERS) throw new Error("Invalid provider policy list");
    const byProvider = new Map<string, ReadonlySet<string>>();
    for (const { provider, origins } of policies) {
        if (!provider || byProvider.has(provider) || !Array.isArray(origins) || !origins.length || origins.length > MAX_ORIGINS) {
            throw new Error("Invalid provider policy");
        }
        for (const origin of origins) {
            if (approvedOrigin(origin, undefined).origin !== origin) throw new Error("Noncanonical provider origin");
        }
        byProvider.set(provider, new Set(origins));
    }
    return byProvider;
}

function loopback(url: URL) {
    const host = url.hostname.replace(/\.$/, "");
    return host === "localhost" || host === "[::1]" || /^127\./.test(host) && /^127(?:\.\d{1,3}){3}$/.test(host);
}

function redirectError(status: number) {
    return status >= 300 && status < 400 ? new Error(`Provider redirect rejected (HTTP ${status})`) : undefined;
}

type Controller = { abort(error: Error): void };
type Handler = { onResponseStart?: (control: Controller, status: number, ...args: unknown[]) => void };
type Dispatch = (opts: { origin: string | URL }, handler: Handler) => boolean;

function rejectRedirects(handler: Handler): Handler {
    return new Proxy(handler, {
        get(target, prop) {
            if (prop === "onResponseStart") {
                return (control: Controller, status: number, ...args: unknown[]) => {
                    const error = redirectError(status);
                    if (error) control.abort(error);
                    else target.onResponseStart?.(control, status, ...args);
                };
            }
            const value = Reflect.get(target, prop, target);
            return typeof value === "function" ? value.bind(target) : value;
        },
    });
}

function nativeOptions(protocol: string, args: unknown[]) {
    const [input, second, third] = args;
    if (typeof input === "string" || input instanceof URL) {
        const options = { ...urlToHttpOptions(new URL(input)), ...(typeof second === "object" ? second : {}) };
        return { options, callback: typeof second === "function" ? second : third };
    }
    return { options: { protocol, ...input as RequestOptions }, callback: second };
}

function nativeOrigin(protocol: string, options: RequestOptions, origins: Scope["origins"]) {
    if (options.protocol !== protocol || options.socketPath || options.createConnection || (options.path && !options.path.startsWith("/"))) {
        throw new Error("Invalid native provider request options");
    }
    const host = options.hostname || options.host || "localhost";
    const hostname = host.includes(":") && !host.startsWith("[") ? `[${host}]` : host;
    return approvedOrigin(`${protocol}//${hostname}${options.port ? `:${options.port}` : ""}`, origins);
}

type AgentFor = (url: URL) => http.Agent;

function checkedNative(original: NativeRequest, protocol: string, scope: AsyncLocalStorage<Scope>, agentFor: AgentFor): NativeRequest {
    return ((...args: unknown[]) => {
        const active = scope.getStore();
        if (!active) return Reflect.apply(original, undefined, args);
        const { options, callback } = nativeOptions(protocol, args);
        const url = nativeOrigin(protocol, options, active.origins);
        let req: ClientRequest;
        req = original({ ...options, agent: agentFor(url) }, (response: IncomingMessage) => {
            const error = active.origins && redirectError(response.statusCode ?? 0);
            if (error) req.destroy(error);
            else if (typeof callback === "function") callback(response);
        });
        return req;
    }) as NativeRequest;
}

function installNative(scope: AsyncLocalStorage<Scope>, agentFor: AgentFor) {
    const { request: httpRequest, get: httpGet } = http;
    const { request: httpsRequest, get: httpsGet } = https;
    for (const [protocol, module] of [["http:", http], ["https:", https]] as const) {
        const originalGet = module.get;
        module.request = checkedNative(module.request, protocol, scope, agentFor);
        module.get = ((...args: unknown[]) => {
            if (!scope.getStore()) return Reflect.apply(originalGet, undefined, args);
            const req = Reflect.apply(module.request, undefined, args);
            req.end();
            return req;
        }) as typeof module.get;
    }
    syncBuiltinESMExports();
    return () => {
        http.request = httpRequest;
        http.get = httpGet;
        https.request = httpsRequest;
        https.get = httpsGet;
        syncBuiltinESMExports();
    };
}

function scopedOptions(model: Model, options: RequestTransforms | undefined, fetch: typeof globalThis.fetch, proxy: string) {
    // Bedrock selects HTTP/1.1 when its proxy env is set. The native hook supplies the actual agent.
    if (model.api === "bedrock-converse-stream") {
        return { ...options, fetch: undefined,
            env: { ...options?.env, http_proxy: proxy, https_proxy: proxy, no_proxy: "," } };
    }
    // The Codex adapter otherwise opens a WebSocket outside the fetch transport.
    return model.api === "openai-codex-responses" ? { ...options, fetch, transport: "sse" } : { ...options, fetch };
}

function catalogFetch(scope: AsyncLocalStorage<Scope>, fetch: typeof globalThis.fetch,
    origins: () => Scope["origins"]) {
    const catalog = new AsyncLocalStorage<"refresh">();
    const original = globalThis.fetch;
    globalThis.fetch = (input, init) => {
        const allowed = catalog.getStore() && origins();
        // Pi's OpenRouter personalization uses global fetch while the public catalog has no credentials.
        if (allowed && typeof input === "string" && new URL(input).pathname.endsWith("/models/user") &&
            new Headers(init?.headers).has("authorization")) {
            return scope.run({ origins: allowed }, () => fetch(input, init));
        }
        return original(input, init);
    };
    return {
        wrap(runtime: Runtime) {
            const refresh = runtime.refresh;
            if (!refresh) return () => {};
            runtime.refresh = function (...args) {
                return catalog.run("refresh", () => refresh.apply(this, args));
            };
            return () => { runtime.refresh = refresh; };
        },
        restore() { globalThis.fetch = original; },
    };
}

/** Install before Pi imports its native HTTP handlers. Own one instance per managed process. */
export function installEgress(piEntry: string, proxy: string, policies: ProviderPolicy[]) {
    const proxyURL = approvedOrigin(proxy, undefined);
    if (!loopback(proxyURL)) throw new Error("The pih CONNECT proxy must be local");
    let byProvider = policiesByProvider(policies);
    const require = createRequire(piEntry);
    const undici = require("undici");
    const { HttpsProxyAgent } = require("https-proxy-agent");
    const scope = new AsyncLocalStorage<Scope>();
    const proxied = new undici.ProxyAgent({ uri: proxyURL, proxyTunnel: true });
    const direct = new undici.Agent();
    const nativeProxy = new HttpsProxyAgent(proxyURL);
    const localHttp = new http.Agent();
    const localHttps = new https.Agent();
    const restoreNative = installNative(scope, (url) =>
        loopback(url) ? (url.protocol === "https:" ? localHttps : localHttp) : nativeProxy);
    const guard = (dispatch: Dispatch): Dispatch => (opts, handler) => {
        const active = scope.getStore();
        approvedOrigin(opts.origin, active?.origins);
        return dispatch(opts, active?.origins ? rejectRedirects(handler) : handler);
    };
    const dispatcher = new undici.Dispatcher();
    const route: Dispatch = (opts, handler) => {
        const url = new URL(opts.origin);
        return (loopback(url) ? direct : proxied).dispatch(opts, handler);
    };
    dispatcher.dispatch = route;
    const guarded = dispatcher.compose(guard);
    // Use a request dispatcher because Pi can replace the process-wide dispatcher.
    const fetch: typeof globalThis.fetch = (input, init) => undici.fetch(input, { ...init, dispatcher: guarded });
    const catalog = catalogFetch(scope, fetch, () => byProvider.get("openrouter"));

    return {
        wrap(original: Stream): Stream {
            return function (this: unknown, model, context, options) {
                const origins = byProvider.get(model.provider);
                return scope.run({ origins }, () =>
                    original.call(this, model, context, scopedOptions(model, options, fetch, proxyURL.href)));
            };
        },
        attach(runtime: Runtime) {
            const originals = new Map<(typeof REQUEST_METHODS)[number], Stream>();
            const restoreCatalog = catalog.wrap(runtime);
            for (const method of REQUEST_METHODS) {
                const original = runtime[method];
                if (typeof original !== "function") continue;
                originals.set(method, original);
                runtime[method] = this.wrap(original);
            }
            return () => {
                restoreCatalog();
                for (const [method, original] of originals) runtime[method] = original;
            };
        },
        replacePolicies(next: ProviderPolicy[]) {
            byProvider = policiesByProvider(next);
        },
        async close() {
            catalog.restore();
            restoreNative();
            nativeProxy.destroy();
            localHttp.destroy();
            localHttps.destroy();
            await Promise.all([proxied.destroy(), direct.destroy()]);
        },
    };
}
