// Routes Pi's OSC 52 clipboard writes to the attached terminal.
import type { VirtualTerminal } from "./virtual-terminal.ts";

const OSC52 = "\x1b]52;";
// The newest host terminal of each stream; one wrapper per stream, later hosts replace the target.
const targets = new WeakMap<NodeJS.WriteStream, VirtualTerminal>();

// Pi's copy writes OSC 52 straight to process.stdout (WSL with Windows Terminal, SSH, headless Linux).
// In the host process stdout is a log, not the user's terminal, so Pi showed "Copied!" and the
// clipboard stayed empty. Every other stdout write is left alone.
export function routeClipboard(terminal: VirtualTerminal, stdout: NodeJS.WriteStream = process.stdout) {
    const wrapped = targets.has(stdout);
    targets.set(stdout, terminal);
    if (wrapped) return;
    const write = stdout.write.bind(stdout) as (...args: unknown[]) => boolean;
    stdout.write = ((chunk: unknown, ...rest: unknown[]) => {
        const text = typeof chunk === "string" ? chunk : chunk instanceof Uint8Array ? Buffer.from(chunk).toString("utf8") : "";
        const target = targets.get(stdout);
        if (!target || !text.startsWith(OSC52)) return write(chunk, ...rest);
        target.write(text);
        const done = rest.find((arg) => typeof arg === "function") as (() => void) | undefined;
        if (done) queueMicrotask(done);
        return true;
    }) as typeof stdout.write;
}
