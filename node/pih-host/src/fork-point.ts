import type { SessionManager } from "@earendil-works/pi-coding-agent";

const MAX_BRANCH_SCAN = 200_000;

export function latestForkPoint(manager: SessionManager, runId?: string) {
    const branch = manager.getBranch();
    if (branch.length > MAX_BRANCH_SCAN) throw new Error("Session branch exceeds the fork scan limit");
    const ancestors = new Set(branch.map((entry) => entry.id));
    let native: string | null = null;
    for (let i = branch.length - 1; i >= 0; i--) {
        const entry = branch[i];
        ancestors.delete(entry.id);
        if (entry.type === "custom" && entry.customType === "pih.run") {
            if (native) return native;
            const data = entry.data;
            if (typeof data === "object" && data !== null && "outcome" in data && data.outcome === "completed" &&
                (runId === undefined || "runId" in data && data.runId === runId) &&
                "entryId" in data && typeof data.entryId === "string" && ancestors.has(data.entryId)) return data.entryId;
            native = null;
        } else if (entry.type === "custom" && entry.customType === "pih.input") {
            native = null;
        } else if (runId === undefined && entry.type === "message" && entry.message.role === "assistant" &&
            entry.message.stopReason === "stop" && !entry.message.content.some((part) => part.type === "toolCall")) {
            native ??= entry.id;
        }
    }
    return native;
}
