import type { AgentSessionRuntime } from "@earendil-works/pi-coding-agent";

const MAX_TITLE_OUTPUT_BYTES = 8192;
const MAX_TITLE_TOKENS = 512;
const MAX_TITLE_EVENTS = 16_384;
const TITLE_TIMEOUT_MS = 30_000;

export async function generateTitle(runtime: AgentSessionRuntime, prompt: string, timestamp: number, peer?: AbortSignal) {
    const session = runtime.session;
    if (session.sessionName) return { name: session.sessionName };
    if (!session.model) throw new Error("No model selected for the title");
    const stop = new AbortController();
    const signals = [stop.signal, AbortSignal.timeout(TITLE_TIMEOUT_MS)];
    if (peer) signals.push(peer);
    const signal = AbortSignal.any(signals);
    // Use the same provider and thinking level without entering the agent loop or sharing its history.
    const stream = runtime.services.modelRuntime.streamSimple(session.model, {
        messages: [{ role: "user", content: prompt, timestamp }],
    }, {
        signal, maxTokens: MAX_TITLE_TOKENS, cacheRetention: "none",
        reasoning: session.thinkingLevel === "off" ? undefined : session.thinkingLevel,
    });
    try {
        let outputBytes = 0;
        let events = 0;
        for await (const event of stream) {
            if (++events > MAX_TITLE_EVENTS) throw new Error("Title response exceeded event limit");
            if (event.type !== "text_delta" && event.type !== "thinking_delta") continue;
            outputBytes += Buffer.byteLength(event.delta);
            if (outputBytes > MAX_TITLE_OUTPUT_BYTES) throw new Error("Title response too large");
        }
        const result = await stream.result();
        if (result.stopReason !== "stop") throw new Error("Title request did not complete");
        const text = result.content.flatMap((part) => part.type === "text" ? [part.text] : []).join("");
        if (Buffer.byteLength(text) > MAX_TITLE_OUTPUT_BYTES) throw new Error("Title response too large");
        return { text };
    } finally {
        stop.abort();
    }
}
