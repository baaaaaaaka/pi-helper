import type { SessionManager } from "@earendil-works/pi-coding-agent";

const MAX_BRANCH_SCAN = 200_000;

export function latestForkPoint(manager: SessionManager) {
    const branch = manager.getBranch();
    if (branch.length > MAX_BRANCH_SCAN) throw new Error("Session branch exceeds the fork scan limit");
    let native: string | null = null;
    for (let i = branch.length - 1; i >= 0; i--) {
        const entry = branch[i];
        if (entry.type === "custom" && entry.customType === "pih.run") {
            const data = entry.data;
            if (typeof data === "object" && data !== null && "outcome" in data && data.outcome === "completed" &&
                "entryId" in data && typeof data.entryId === "string") return data.entryId;
            native = null;
        } else if (entry.type === "custom" && entry.customType === "pih.input") {
            native = null;
        } else if (entry.type === "message" && entry.message.role === "assistant" &&
            entry.message.stopReason === "stop" && !entry.message.content.some((part) => part.type === "toolCall")) {
            native ??= entry.id;
        }
    }
    return native;
}
