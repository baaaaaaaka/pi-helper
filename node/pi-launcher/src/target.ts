import type { Args } from "@earendil-works/pi-coding-agent";
import { canonical } from "../../pih-control/src/session-path.ts";
import type { NativePi, Pi } from "./pi.ts";
import type { SessionLocks } from "./locks.ts";

type Manager = InstanceType<Pi["SessionManager"]>;
type Settings = InstanceType<Pi["SettingsManager"]>;
export type Workspace = { cwd: string; sessionDir?: string; settings: Settings };

export function workspace(native: NativePi, parsed: Args, cwd: string, agentDir: string): Workspace {
    const settings = native.pi.SettingsManager.create(cwd, agentDir);
    if (parsed.useTheme) settings.applyOverrides({ theme: parsed.useTheme });
    const dir = parsed.sessionDir || process.env.PI_CODING_AGENT_SESSION_DIR || settings.getSessionDir();
    return { cwd, settings, sessionDir: dir ? native.normalizePath(dir) : undefined };
}

async function choose(native: NativePi, parsed: Args, { cwd, sessionDir, settings }: Workspace) {
    if (parsed.session || parsed.fork) return parsed;
    if (parsed.resume) {
        const list = native.pi.SessionManager;
        const path = await native.selectSession(
            (progress, signal) => list.list(cwd, sessionDir, progress, signal),
            (progress, signal) => list.listAll(sessionDir, progress, signal),
            settings,
        );
        return path ? { ...parsed, session: path, resume: undefined } : undefined;
    }
    if (parsed.continue) {
        const fallback = native.getDefaultSessionDir(cwd);
        const filter = sessionDir && canonical(sessionDir) !== canonical(fallback) ? cwd : undefined;
        const path = native.findMostRecentSession(sessionDir ?? fallback, filter);
        return { ...parsed, session: path ?? undefined, continue: undefined };
    }
    return parsed;
}

export async function prepareSession(native: NativePi, parsed: Args, where: Workspace,
    locks: SessionLocks, pin: (path: string) => string) {
    const selected = await choose(native, parsed, where);
    if (!selected) return undefined;
    const manager = native.pi.SessionManager;
    const { open, create, forkFrom } = manager;
    manager.open = (file, ...rest) => open.call(manager, pin(file), ...rest);
    manager.create = (...args) => {
        const next = create.apply(manager, args);
        pin(next.getSessionFile()!);
        return next;
    };
    manager.forkFrom = (source, ...rest) => {
        const file = pin(source);
        const next = locks.replacing(() => forkFrom.call(manager, file, ...rest));
        pin(next.getSessionFile()!);
        return next;
    };
    try {
        const prepared = await native.createSessionManager(selected, where.cwd, where.sessionDir, where.settings);
        locks.retain(canonical(prepared.getSessionFile()!));
        return prepared;
    } finally {
        Object.assign(manager, { open, create, forkFrom });
    }
}

export function usePrepared(pi: Pi, prepared?: Manager) {
    if (!prepared) return () => {};
    const manager = pi.SessionManager;
    const open = manager.open;
    const restore = () => { manager.open = open; };
    const path = canonical(prepared.getSessionFile()!);
    manager.open = (file, dir, cwd) => {
        if (file !== path || cwd !== undefined) return open.call(manager, file, dir, cwd);
        restore();
        return prepared;
    };
    return restore;
}
