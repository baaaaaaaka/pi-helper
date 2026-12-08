import type { AgentSession } from "@earendil-works/pi-coding-agent";
import type { HostEvent } from "../../pih-host/src/protocol.ts";

type Continuation = Pick<AgentSession, "agent"> & {
    _agentRunAbortRequested: boolean;
    _isAgentRunActive: boolean;
    _emitAgentSettled(): Promise<void>;
    _handlePostAgentRun(): Promise<boolean>;
};

const MAX_CONTINUATIONS = 128;

export async function continueQueue(session: object, report: (event: HostEvent) => void) {
    // Pi 1.8's public Agent.continue() preserves the queued objects but does
    // not enter the AgentSession retry and settlement lifecycle.
    const pi = session as Continuation;
    const agent = pi.agent;
    if (typeof agent?.hasQueuedMessages === "function" && !agent.hasQueuedMessages()) return;
    if (typeof agent?.hasQueuedMessages !== "function" || typeof agent.continue !== "function" ||
        typeof pi._agentRunAbortRequested !== "boolean" || typeof pi._isAgentRunActive !== "boolean" ||
        typeof pi._emitAgentSettled !== "function" || typeof pi._handlePostAgentRun !== "function") {
        report({ type: "fault", message: "continuation unavailable" });
        return;
    }
    await resume(pi);
}

async function resume(pi: Continuation) {
    pi._agentRunAbortRequested = false;
    pi._isAgentRunActive = true;
    try {
        for (let attempt = 0; attempt < MAX_CONTINUATIONS; attempt++) {
            await pi.agent.continue();
            if (pi._agentRunAbortRequested || !await pi._handlePostAgentRun()) return;
        }
        throw new Error("Pi continuation limit exceeded");
    } finally {
        await pi._emitAgentSettled();
    }
}
