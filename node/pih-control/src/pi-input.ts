import type { AgentSession } from "@earendil-works/pi-coding-agent";

export function continueQueue(session: AgentSession) {
    if (!session.agent.hasQueuedMessages()) return;
    // Pi 1.8's public Agent.continue() preserves the queued objects but does
    // not enter the AgentSession retry and settlement lifecycle.
    const pi = session as unknown as {
        _agentRunAbortRequested: boolean;
        _isAgentRunActive: boolean;
        _emitAgentSettled(): Promise<void>;
        _handlePostAgentRun(): Promise<boolean>;
    };
    if (typeof pi._emitAgentSettled !== "function" || typeof pi._handlePostAgentRun !== "function") {
        throw new Error("Installed Pi has no managed continuation seam");
    }
    return resume(session, pi);
}

async function resume(session: AgentSession, pi: {
    _agentRunAbortRequested: boolean;
    _isAgentRunActive: boolean;
    _emitAgentSettled(): Promise<void>;
    _handlePostAgentRun(): Promise<boolean>;
}) {
    pi._agentRunAbortRequested = false;
    pi._isAgentRunActive = true;
    const MAX_CONTINUATIONS = 128;
    try {
        for (let attempt = 0; attempt < MAX_CONTINUATIONS; attempt++) {
            await session.agent.continue();
            if (pi._agentRunAbortRequested || !await pi._handlePostAgentRun()) return;
        }
        throw new Error("Pi continuation limit exceeded");
    } finally {
        await pi._emitAgentSettled();
    }
}
