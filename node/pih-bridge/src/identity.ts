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

export function updateCommand(api: Parameters<ExtensionFactory>[0], command: string) {
    api.registerCommand("update", {
        description: "Upgrade managed Pi",
        async handler(args, ctx) {
            const version = args.trim();
            try {
                const result = await api.exec(command, version ? ["--upgrade-pi", version] : ["--upgrade-pi"]);
                const message = result.code === 0 ? result.stdout : result.stderr;
                ctx.ui.notify(message.trim() || "pih --upgrade-pi exited with status " + result.code,
                    result.code === 0 ? "info" : "error");
            } catch (error) {
                ctx.ui.notify(String(error), "error");
            }
        },
    });
}
