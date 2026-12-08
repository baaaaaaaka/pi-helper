import { statSync } from "node:fs";
import type { ExtensionFactory } from "@earendil-works/pi-coding-agent";
import { canonical, readHeader } from "../../pih-control/src/session-path.ts";
import type { NativePi } from "./pi.ts";
import type { SessionLocks } from "./locks.ts";

function storedCwd(path: string, native: NativePi) {
    try {
        const header = readHeader(path) as { cwd?: unknown } | undefined;
        return typeof header?.cwd === "string" ? native.resolvePath(header.cwd) : undefined;
    } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
        return undefined;
    }
}

type Restart = { kind: "stay" } | { kind: "restart"; path: string };

export function createGuard(native: NativePi, locks: SessionLocks, launchCwd: string) {
    let transition: Restart = { kind: "stay" };
    let importCwd: string | undefined;
    const factory: ExtensionFactory = (pi) => {
        pi.on("session_before_switch", (event, ctx) => {
            if (!event.targetSessionFile) return;
            try {
                const path = locks.pin(native.resolvePath(event.targetSessionFile));
                const cwd = importCwd ?? storedCwd(path, native) ?? launchCwd;
                if (statSync(cwd, { throwIfNoEntry: false })?.isDirectory() && canonical(cwd) !== canonical(ctx.cwd)) {
                    transition = { kind: "restart", path };
                    ctx.shutdown();
                    return { cancel: true };
                }
            } catch (error) {
                ctx.ui.notify(String(error), "error");
                return { cancel: true };
            }
        });
        pi.on("session_start", (_event, ctx) => {
            try {
                const file = ctx.sessionManager.getSessionFile();
                locks.retain(file ? locks.pin(file) : undefined);
            } catch (error) {
                ctx.shutdown();
                throw error;
            }
        });
    };
    return {
        factory,
        transition: () => transition,
        async importing<T>(action: () => Promise<T>, cwd: string) {
            importCwd = cwd;
            try {
                return await action();
            } finally {
                importCwd = undefined;
            }
        },
    };
}

type Guard = ReturnType<typeof createGuard>;
type Runtime = InstanceType<NativePi["pi"]["AgentSessionRuntime"]>;
type Method = "newSession" | "switchSession" | "fork" | "importFromJsonl";
type Replacement = (this: Runtime, ...args: any[]) => Promise<unknown>;

export function protectReplacements(native: NativePi, locks: SessionLocks, guard: Guard) {
    const runtime = native.pi.AgentSessionRuntime.prototype as Record<Method, Replacement>;
    const methods = ["newSession", "switchSession", "fork", "importFromJsonl"] as const;
    const restore: (() => void)[] = [];
    let phase: "idle" | "replacing" = "idle";
    for (const method of methods) {
        const replace = runtime[method];
        restore.push(() => { runtime[method] = replace; });
        runtime[method] = async function (...args) {
            if (phase !== "idle" || guard.transition().kind === "restart") {
                throw new Error("Pi is already replacing its session");
            }
            phase = "replacing";
            try {
                const act = () => locks.replacing(() => replace.apply(this, args));
                if (method !== "importFromJsonl") return await act();
                checkImport(native, this.cwd, args[0], args[1]);
                return await guard.importing(act, this.cwd);
            } finally {
                phase = "idle";
                const active = this.session.sessionFile;
                if (guard.transition().kind === "stay") locks.retain(active ? canonical(active) : undefined);
            }
        };
    }
    return () => { for (const restoreMethod of restore) restoreMethod(); };
}

function checkImport(native: NativePi, current: string, source: string, override?: string) {
    const cwd = override ?? storedCwd(native.resolvePath(source), native);
    if (cwd && canonical(cwd) !== canonical(current)) {
        throw new Error("Open this session with --session to use the target project's trust settings");
    }
}

type RenameSelector = {
    confirmRename(value: string): Promise<void>;
    header: { setStatusMessage(message: { type: "error"; message: string }, duration: number): void };
    requestRender(): void;
};

const SELECTOR_ERROR_MS = 3_000;

export function protectRename(native: NativePi) {
    const selector = native.pi.SessionSelectorComponent.prototype as unknown as RenameSelector;
    const rename = selector.confirmRename;
    // Pi 1.8 invokes the async rename callback without observing its rejection.
    selector.confirmRename = async function (value) {
        try {
            await rename.call(this, value);
        } catch (error) {
            this.header.setStatusMessage({ type: "error", message: String(error) }, SELECTOR_ERROR_MS);
            this.requestRender();
        }
    };
    return () => { selector.confirmRename = rename; };
}
