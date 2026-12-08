import { resolve } from "node:path";
import { pathToFileURL } from "node:url";

export type Pi = typeof import("@earendil-works/pi-coding-agent");

export async function loadPi(entry: string) {
    const url = entry.startsWith("file:") ? new URL(entry) : pathToFileURL(resolve(entry));
    const [pi, cli, agentDir, picker, sessions, paths, cwd] = await Promise.all([
        import(url.href) as Promise<Pi>,
        import(new URL("main.js", url).href),
        import(new URL("cli/agent-dir-arg.js", url).href),
        import(new URL("cli/session-picker.js", url).href),
        import(new URL("core/session-manager.js", url).href),
        import(new URL("utils/paths.js", url).href),
        import(new URL("core/session-cwd.js", url).href),
    ]);
    return {
        pi,
        createSessionManager: cli.createSessionManager as (
            parsed: ReturnType<Pi["parseArgs"]>, cwd: string, sessionDir: string | undefined,
            settings: InstanceType<Pi["SettingsManager"]>
        ) => Promise<InstanceType<Pi["SessionManager"]>>,
        applyAgentDirArg: agentDir.applyAgentDirArg as (args: string[]) =>
            { kind: "ok"; args: string[] } | { kind: "error"; message: string },
        selectSession: picker.selectSession as (
            current: (...params: any[]) => Promise<any[]>, all: (...params: any[]) => Promise<any[]>,
            settings: InstanceType<Pi["SettingsManager"]>
        ) => Promise<string | null>,
        getDefaultSessionDir: sessions.getDefaultSessionDir as (cwd: string) => string,
        findMostRecentSession: sessions.findMostRecentSession as (dir: string, cwd?: string) => string | null,
        assertValidSessionId: sessions.assertValidSessionId as (id: string) => void,
        normalizePath: paths.normalizePath as (path: string) => string,
        resolvePath: paths.resolvePath as (path: string, cwd?: string) => string,
        getMissingSessionCwdIssue: cwd.getMissingSessionCwdIssue as (
            manager: InstanceType<Pi["SessionManager"]>, cwd: string
        ) => unknown,
    };
}

export type NativePi = Awaited<ReturnType<typeof loadPi>>;
