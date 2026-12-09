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

export function updateCommand(api: Parameters<ExtensionFactory>[0], command: string,
    mode: "standalone" | "hosted" = "standalone") {
    let pending: Promise<void> | undefined;
    const upgrade = async (args: string, ctx: Parameters<Parameters<typeof api.registerCommand>[1]["handler"]>[1]) => {
        const version = args.trim();
        try {
            const result = await api.exec(command, version ? ["--upgrade-pi", version] : ["--upgrade-pi"]);
            const message = result.code === 0 ? result.stdout : result.stderr;
            ctx.ui.notify(message.trim() || "pih --upgrade-pi exited with status " + result.code,
                result.code === 0 ? "info" : "error");
        } catch (error) {
            ctx.ui.notify(String(error), "error");
        }
    };
    api.registerCommand("update", {
        description: "Upgrade managed Pi",
        handler(args, ctx) {
            if (mode === "standalone") return upgrade(args, ctx);
            // The daemon cannot finish draining while its own command is still pending.
            pending ??= upgrade(args, ctx).catch((error) => console.error(error)).finally(() => { pending = undefined; });
        },
    });
}
