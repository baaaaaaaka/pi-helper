import type { ExtensionFactory } from "@earendil-works/pi-coding-agent";

export const LAUNCHER_PID_ENV = "PIH_LAUNCHER_PID";

export function identify(source: "launcher" | "direct"): ExtensionFactory {
    return (pi) => {
        pi.on("session_start", (event, ctx) => {
            if (event.reason === "reload" || !ctx.sessionManager.getSessionFile()) return;
            pi.appendEntry("pih.bridge", { source, sessionId: ctx.sessionManager.getSessionId() });
        });
    };
}
