const ESC = "\x1b";
const ST = ESC + "\\";
const ANSI = [
    "0000/0000/0000", "cccc/0000/0000", "0000/cccc/0000", "cccc/cccc/0000",
    "0000/0000/cccc", "cccc/0000/cccc", "0000/cccc/cccc", "cccc/cccc/cccc",
    "6666/6666/6666", "ffff/0000/0000", "0000/ffff/0000", "ffff/ffff/0000",
    "0000/0000/ffff", "ffff/0000/ffff", "0000/ffff/ffff", "ffff/ffff/ffff",
];

export const CSI = ESC + "[";
export const FRAME_END = CSI + "?2026l";
export const RESET = CSI + "?2026l" + CSI + "?1000l" + CSI + "?1002l" + CSI + "?1003l" +
    CSI + "?1006l" + CSI + "?2031l" + CSI + "?1004l" + CSI + "?2004l" + CSI + "?7h" +
    CSI + "?25h" + CSI + "?1049l" + CSI + "0m";

type Query = { reply?: string; accepts: RegExp };
export function describeQuery(sequence: string): Query | undefined {
    if (sequence === CSI + "c" || sequence === CSI + "0c") {
        return { reply: CSI + "?1;2c", accepts: /^\x1b\[\?[0-9;]+c$/ };
    }
    if (sequence === CSI + "?u") return { accepts: /^\x1b\[\?\d+u$/ };
    if (sequence === CSI + "16t") {
        return { reply: CSI + "6;16;8t", accepts: /^\x1b\[6;\d+;\d+t$/ };
    }
    if (/^\x1b\]7501;\?(?:\x07|\x1b\\)$/.test(sequence)) {
        return { accepts: /^\x1b\]7501;\?[^\x07\x1b]*(?:\x07|\x1b\\)$/ };
    }
    const color = /^\x1b\]((?:1[01])|4;(\d{1,2}));\?(?:\x07|\x1b\\)$/.exec(sequence);
    if (!color) return undefined;
    const channel = color[1];
    const rgb = channel === "10" ? ANSI[7] : channel === "11" ? ANSI[0] : ANSI[Number(color[2])];
    if (!rgb) return undefined;
    const accepts = new RegExp("^\\x1b\\]" + channel + ";(?:rgb:[0-9a-f/]+|#[0-9a-f]+)(?:\\x07|\\x1b\\\\)$", "i");
    return { reply: ESC + "]" + channel + ";rgb:" + rgb + ST, accepts };
}

const MODES = new Set(["7", "25", "1000", "1002", "1003", "1004", "1006", "1049", "2004", "2031"]);
export function modeChange(sequence: string) {
    const match = /^\x1b\[\?(\d+)([hl])$/.exec(sequence);
    return match && MODES.has(match[1]) ? { mode: match[1], command: sequence } : undefined;
}

const MAX_SEQUENCE = 512;
const MAX_TOKENS_PER_WRITE = 1024 * 1024;
const CONTROL = /\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))/g;
const INCOMPLETE = /\x1b(?:\[[0-?]*[ -/]*|\][^\x07\x1b]*\x1b?)?$/;

export class TerminalSequences {
    private partial = "";

    visit(chunk: string, forward: (text: string) => void, sequence: (text: string) => void) {
        const data = this.partial + chunk;
        this.partial = "";
        let offset = 0;
        let count = 0;
        for (const match of data.matchAll(CONTROL)) {
            if (++count > MAX_TOKENS_PER_WRITE) throw new Error("Too many terminal sequences");
            if (match.index > offset) forward(data.slice(offset, match.index));
            sequence(match[0]);
            offset = match.index + match[0].length;
        }
        const tail = data.slice(offset);
        const suffix = INCOMPLETE.exec(tail.slice(-MAX_SEQUENCE));
        this.partial = suffix?.[0] ?? "";
        if (tail.length > this.partial.length) forward(tail.slice(0, tail.length - this.partial.length));
    }
}
