// Background work that an extension keeps running after Pi's turn ends (pi-subagents async runs).
import type { EventBus } from "@earendil-works/pi-coding-agent";

export type Background = {
    // True once the extension answered; a run end never waits on an extension that is not there.
    readonly present: boolean;
    // Number of live background runs owned by the current session; 0 when no extension answers.
    pending(): Promise<number>;
    // Stops every live background run (helper cancel of the waiting request).
    stop(): Promise<void>;
    // Calls changed whenever the extension reports a run starting, ending or changing.
    onChange(changed: () => void): () => void;
};

// pi-subagents RPC over the session's extension event bus (protocol version 1).
const REQUEST = "subagents:rpc:v1:request";
const REPLY = "subagents:rpc:v1:reply:";
const READY = "subagents:rpc:v1:ready";
const CHANGES = ["subagent:async-started", "subagent:async-complete", "subagent:jobs-changed", "subagent:process-terminal"];
// The extension answers status from memory; a missing extension never answers.
const REPLY_TIMEOUT_MS = 2_000;
const TERMINAL = new Set(["complete", "failed", "partial", "paused", "stopped", "rejected"]);

type Reply = { success?: boolean; data?: { asyncSnapshot?: { runs?: { id?: unknown; state?: unknown }[] } } };

export function subagentBackground(events: EventBus, newId: () => string): Background {
    const call = (method: string, params?: object) => new Promise<Reply | undefined>((resolve) => {
        const requestId = "pih-" + newId();
        const timer = setTimeout(() => { off(); resolve(undefined); }, REPLY_TIMEOUT_MS);
        const off = events.on(REPLY + requestId, (data) => {
            clearTimeout(timer);
            off();
            resolve(data as Reply);
        });
        events.emit(REQUEST, { version: 1, requestId, method, ...(params ? { params } : {}), source: { extension: "pih" } });
    });
    // Probe once at load so a session without the extension never waits for a reply at the end of a run.
    let present = false;
    void call("ping").then((reply) => { if (reply?.success) present = true; });
    for (const channel of [READY, ...CHANGES]) events.on(channel, () => { present = true; });
    const live = async () => {
        const reply = await call("status");
        // Trust boundary: the reply comes from a third-party extension.
        const runs = reply?.success ? reply.data?.asyncSnapshot?.runs ?? [] : [];
        return runs.filter((run) => typeof run.state === "string" && !TERMINAL.has(run.state))
            .flatMap((run) => typeof run.id === "string" ? [run.id] : []);
    };
    return {
        get present() { return present; },
        pending: async () => (await live()).length,
        stop: async () => {
            for (const id of await live()) await call("stop", { id });
        },
        onChange: (changed) => {
            const offs = CHANGES.map((channel) => events.on(channel, changed));
            return () => { for (const off of offs) off(); };
        },
    };
}
