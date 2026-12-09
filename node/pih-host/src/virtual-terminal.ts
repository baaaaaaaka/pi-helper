import { CSI, FRAME_END, RESET, TerminalSequences, describeQuery, modeChange } from "./terminal-sequences.ts";
import type { TerminalEvent } from "./protocol.ts";

const DEFAULT_COLUMNS = 80;
const DEFAULT_ROWS = 24;
const MAX_QUERIES = 64;
const MAX_REPLY = 512;

export type TerminalClient = (event: TerminalEvent) => boolean;

type PendingQuery = { accepts: RegExp; partial: string; receive?: (data: string) => void };

export class VirtualTerminal {
    columns = DEFAULT_COLUMNS;
    rows = DEFAULT_ROWS;
    kittyProtocolActive = false;
    onKittyProtocol?: (active: boolean) => void;
    private readonly parser = new TerminalSequences();
    private readonly modes = new Map<string, string>();
    private readonly queries = new Map<number, PendingQuery>();
    private client?: TerminalClient;
    private input?: (data: string) => void;
    private resizeInput?: () => void;
    private framePending = false;
    private silent = false;
    private queryId = 0;
    private progress = false;
    private keyboardFallback = false;
    private title = "";

    private readonly changed: () => void;

    constructor(changed = () => {}) { this.changed = changed; }

    start(input: (data: string) => void, resize: () => void) {
        this.input = input;
        this.resizeInput = resize;
        this.write(CSI + "?2004h" + CSI + "?1004h");
    }

    stop() {
        this.write(CSI + "?2004l" + CSI + "?1004l");
        this.input = undefined;
        this.resizeInput = undefined;
    }

    drainInput() { return Promise.resolve(); }

    attach(client: TerminalClient, columns: number, rows: number) {
        this.detach("replaced");
        this.client = client;
        this.changed();
        this.columns = columns;
        this.rows = rows;
        const altScreen = this.modes.get("1049");
        const replay = [altScreen, ...[...this.modes].filter(([mode]) => mode !== "1049").map(([, seq]) => seq)];
        if (this.title) replay.push(this.title);
        if (this.progress) replay.push("\x1b]9;4;3\x07");
        this.output(replay.join(""));
        this.framePending = this.client === client;
        if (this.framePending) this.negotiateKeyboard();
    }

    private negotiateKeyboard() {
        this.output(CSI + ">7u");
        const kitty = CSI + "?u";
        this.query(kitty, describeQuery(kitty)!, (data) => {
            if (data === CSI + "?0u") return this.enableKeyboardFallback();
            if (this.keyboardFallback) {
                this.keyboardFallback = false;
                this.output(CSI + ">4;0m");
            }
            if (!this.client) return;
            this.kittyProtocolActive = true;
            this.onKittyProtocol?.(true);
        });
        // The DA1 reply marks the end of negotiation on a terminal without Kitty.
        const attributes = CSI + "c";
        this.query(attributes, describeQuery(attributes)!, () => this.enableKeyboardFallback());
    }

    private enableKeyboardFallback() {
        if (this.kittyProtocolActive || this.keyboardFallback) return;
        this.keyboardFallback = true;
        this.output(CSI + ">4;2m");
    }

    detach(reason: Extract<TerminalEvent, { type: "terminal_closed" }>["reason"]) {
        const client = this.client;
        this.client = undefined;
        this.framePending = false;
        this.queries.clear();
        if (!client) return;
        this.kittyProtocolActive = false;
        this.onKittyProtocol?.(false);
        const keys = CSI + "<u" + (this.keyboardFallback ? CSI + ">4;0m" : "");
        this.keyboardFallback = false;
        this.changed();
        client({ type: "terminal_output", data: keys + RESET + (this.progress ? "\x1b]9;4;0\x07" : "") });
        client({ type: "terminal_closed", reason });
    }

    receive(client: TerminalClient, data: string) {
        if (client !== this.client) throw new Error("Terminal is attached elsewhere");
        if (data === "\x1a" || /^\x1b\[(?:122;5(?::[12])?u|27;5;122~)$/.test(data)) {
            this.detach("suspend");
            return;
        }
        this.input?.(data);
    }

    reply(client: TerminalClient, id: number, data: string) {
        if (client !== this.client) return;
        const query = this.queries.get(id);
        if (!query) return;
        query.partial += data;
        if (query.partial.length > MAX_REPLY) {
            this.queries.delete(id);
            throw new Error("Terminal query reply is too large");
        }
        if (!query.accepts.test(query.partial)) return;
        this.queries.delete(id);
        if (query.receive) query.receive(query.partial);
        else this.input?.(query.partial);
    }

    resize(client: TerminalClient, columns: number, rows: number) {
        if (client !== this.client) throw new Error("Terminal is attached elsewhere");
        this.columns = columns;
        this.rows = rows;
        this.resizeInput?.();
    }

    isAttached(client: TerminalClient) { return this.client === client; }
    get attached() { return this.client !== undefined; }

    silence(run: () => void) {
        this.silent = true;
        try {
            run();
        } finally {
            this.silent = false;
        }
    }

    private send(event: TerminalEvent) {
        if (this.silent) return;
        const client = this.client;
        if (client && !client(event) && client === this.client) this.detach("slow");
    }

    private output(data: string) {
        if (data && this.client) this.send({ type: "terminal_output", data });
    }

    private query(data: string, query: NonNullable<ReturnType<typeof describeQuery>>, receive?: PendingQuery["receive"]) {
        if (!this.client) {
            if (query.reply) {
                const input = this.input;
                const reply = query.reply;
                queueMicrotask(() => { if (input === this.input) input?.(reply); });
            }
            return;
        }
        if (this.queries.size === MAX_QUERIES) this.queries.delete(this.queries.keys().next().value!);
        const queryId = ++this.queryId;
        this.queries.set(queryId, { accepts: query.accepts, partial: "", receive });
        this.send({ type: "terminal_query", queryId, data });
    }

    write(data: string) {
        const output: string[] = [];
        const flush = () => {
            this.output(output.join(""));
            output.length = 0;
        };
        this.parser.visit(data, (text) => { if (this.client) output.push(text); }, (text) => {
            const query = describeQuery(text);
            if (query) {
                flush();
                this.query(text, query);
                return;
            }
            const mode = modeChange(text);
            if (mode) this.modes.set(mode.mode, mode.command);
            if (this.client) output.push(text);
            if (!this.silent && this.framePending && text === FRAME_END) {
                flush();
                this.framePending = false;
                this.send({ type: "frame_ready" });
            }
        });
        flush();
    }

    moveBy(lines: number) { if (lines) this.write(CSI + Math.abs(lines) + (lines > 0 ? "B" : "A")); }
    hideCursor() { this.write(CSI + "?25l"); }
    showCursor() { this.write(CSI + "?25h"); }
    clearLine() { this.write(CSI + "2K"); }
    clearFromCursor() { this.write(CSI + "J"); }
    clearScreen() { this.write(CSI + "2J" + CSI + "H"); }

    setTitle(title: string) {
        this.title = "\x1b]0;" + title.replace(/[\x00-\x1f\x7f]/g, "") + "\x07";
        this.write(this.title);
    }

    setProgress(active: boolean) {
        this.progress = active;
        this.write(active ? "\x1b]9;4;3\x07" : "\x1b]9;4;0\x07");
    }

    setProgramStatus(_status: unknown) {
        // A virtual terminal does not advertise OSC 7501 support.
    }
}
