export interface SessionTarget {
    path: string;
    id: string;
}

export interface Image {
    type: "image";
    mimeType: string;
    data: string;
}

export interface Delivery {
    inputId: string;
    target: SessionTarget;
    text: string;
    images?: Image[];
    mode?: "steer" | "follow_up";
    expectedRun?: string;
}

const TERMINAL_VARIABLES = [
    "TERM", "COLORTERM", "TERM_PROGRAM", "TERMINAL_EMULATOR", "ORCA_IMAGE_PROTOCOL",
    "TMUX", "KITTY_WINDOW_ID", "GHOSTTY_RESOURCES_DIR", "WEZTERM_PANE", "WARP_SESSION_ID",
    "WARP_TERMINAL_SESSION_UUID", "ITERM_SESSION_ID", "WT_SESSION", "ALACRITTY_WINDOW_ID",
] as const;
const MAX_TERMINAL_VALUE = 128;
export type TerminalEnvironment = Partial<Record<(typeof TERMINAL_VARIABLES)[number], string>>;

export function withTerminalEnvironment<T>(environment: TerminalEnvironment, run: () => T) {
    const saved = TERMINAL_VARIABLES.map((name) => process.env[name]);
    try {
        for (const name of TERMINAL_VARIABLES) {
            if (environment[name]) process.env[name] = environment[name];
            else delete process.env[name];
        }
        return run();
    } finally {
        for (const [index, name] of TERMINAL_VARIABLES.entries()) {
            if (saved[index] === undefined) delete process.env[name];
            else process.env[name] = saved[index];
        }
    }
}

type Thinking = "off" | "minimal" | "low" | "medium" | "high" | "xhigh" | "max";
const MAX_TITLE_BYTES = 8192;

export type Request = { id: string } & (
    | { type: "hello"; token: string }
    | ({ type: "deliver" } & Delivery)
    | { type: "cancel"; target: SessionTarget; selector: string }
    | { type: "set_model"; target: SessionTarget; provider: string; model: string }
    | { type: "set_thinking"; target: SessionTarget; level: Thinking }
    | { type: "fork_point"; target: SessionTarget; runId?: string }
    | { type: "generate_title" | "name_if_empty"; target: SessionTarget; text: string }
    | { type: "idle_check" | "pause_input" | "resume_input" }
    | { type: "save_and_stop"; token: string }
    | { type: "attach"; columns: number; rows: number; target?: SessionTarget; environment?: TerminalEnvironment }
    | { type: "detach" }
    | { type: "terminal_input"; data: string }
    | { type: "terminal_reply"; queryId: number; data: string }
    | { type: "resize"; columns: number; rows: number }
);

export interface IdleStatus {
    idle: boolean;
    token?: string;
    lastUsed: number;
    running: boolean;
    pendingInput: boolean;
    question: boolean;
    shell: boolean;
    attached: boolean;
}

export type HostEvent =
    | { type: "ready"; target: SessionTarget }
    | { type: "input"; inputId: string; source: "tui" | "teams" | "unknown";
        status: "delivered" | "handled" | "failed" | "wrong_target" | "steer_expired"; target?: SessionTarget; entryId?: string; runId?: string }
    | { type: "run_start"; target: SessionTarget; runId: string }
    | { type: "run_progress"; target: SessionTarget; runId: string; text: string }
    | { type: "run_end"; target: SessionTarget; runId: string; entryId: string | null;
        outcome: "completed" | "aborted" | "error" }
    | { type: "session_event"; target: SessionTarget; event: unknown }
    | { type: "fault"; message: string };

export type TerminalEvent =
    | { type: "terminal_output"; data: string }
    | { type: "terminal_query"; queryId: number; data: string }
    | { type: "frame_ready" }
    | { type: "terminal_closed"; reason: "detach" | "replaced" | "suspend" | "slow" };

export type WireEvent = HostEvent | TerminalEvent |
    { type: "response"; id: string; result?: unknown; error?: string };

const MAX_FRAME = 16 * 1024 * 1024;
const MAX_FRAMES_PER_CHUNK = 16_384;
const MAX_ATTACH_DIMENSION = 1000;
const MAX_IMAGES = 32;
const HEADER = 4;

export function encodeFrame(value: WireEvent | Request) {
    const body = Buffer.from(JSON.stringify(value));
    if (body.length === 0 || body.length > MAX_FRAME) throw new Error("Invalid host frame size");
    const frame = Buffer.allocUnsafe(HEADER + body.length);
    frame.writeUInt32BE(body.length);
    body.copy(frame, HEADER);
    return frame;
}

export class Frames {
    private header = Buffer.alloc(HEADER);
    private body?: Buffer;
    private offset = 0;
    private readonly receive: (value: unknown) => void;

    constructor(receive: (value: unknown) => void) {
        this.receive = receive;
    }

    push(chunk: Buffer) {
        for (let index = 0, count = 0; index < chunk.length; count++) {
            if (count >= MAX_FRAMES_PER_CHUNK) throw new Error("Too many host frames in one read");
            const target = this.body ?? this.header;
            const size = chunk.copy(target, this.offset, index);
            index += size;
            this.offset += size;
            if (this.offset !== target.length) continue;
            this.offset = 0;
            if (!this.body) {
                const length = this.header.readUInt32BE();
                if (length === 0 || length > MAX_FRAME) throw new Error("Invalid host frame size");
                this.body = Buffer.allocUnsafe(length);
            } else {
                this.body = undefined;
                this.receive(JSON.parse(target.toString("utf8")));
            }
        }
    }
}

function object(value: unknown): value is Record<string, unknown> {
    return value !== null && typeof value === "object" && !Array.isArray(value);
}

function target(value: unknown) {
    return object(value) && typeof value.path === "string" && typeof value.id === "string" && value.id.length > 0;
}

function image(value: unknown) {
    return object(value) && value.type === "image" && typeof value.data === "string" &&
        typeof value.mimeType === "string" && value.mimeType.startsWith("image/");
}

function terminalEnvironment(value: unknown) {
    return object(value) && TERMINAL_VARIABLES.every((name) => {
        const item = value[name];
        return item === undefined || typeof item === "string" && item.length <= MAX_TERMINAL_VALUE && /^[ -~]*$/.test(item);
    });
}

function dimension(value: unknown) {
    return typeof value === "number" && Number.isInteger(value) && value >= 1 && value <= MAX_ATTACH_DIMENSION;
}

function deliver(q: Record<string, unknown>) {
    return target(q.target) && typeof q.inputId === "string" && q.inputId.length > 0 &&
        typeof q.text === "string" && (q.mode === undefined || q.mode === "steer" || q.mode === "follow_up") &&
        (q.expectedRun === undefined || q.mode === "steer" && typeof q.expectedRun === "string" && q.expectedRun.length > 0) &&
        (q.images === undefined || Array.isArray(q.images) && q.images.length <= MAX_IMAGES && q.images.every(image));
}

function valid(q: Record<string, unknown>) {
    switch (q.type) {
        case "hello": return typeof q.token === "string" && q.token.length > 0;
        case "save_and_stop": return typeof q.token === "string" && q.token.length > 0;
        case "pause_input":
        case "resume_input":
        case "idle_check": return true;
        case "deliver": return deliver(q);
        case "fork_point": return target(q.target) && (q.runId === undefined || typeof q.runId === "string" && q.runId.length > 0);
        case "generate_title":
        case "name_if_empty":
            return target(q.target) && typeof q.text === "string" && q.text.length > 0 && q.text.length <= MAX_TITLE_BYTES;
        case "cancel": return target(q.target) && typeof q.selector === "string";
        case "set_model": return target(q.target) && typeof q.provider === "string" && typeof q.model === "string";
        case "set_thinking": return target(q.target) && typeof q.level === "string" &&
            ["off", "minimal", "low", "medium", "high", "xhigh", "max"].includes(q.level);
        case "attach":
            return dimension(q.columns) && dimension(q.rows) && (q.target === undefined || target(q.target)) &&
                (q.environment === undefined || terminalEnvironment(q.environment));
        case "resize": return dimension(q.columns) && dimension(q.rows);
        case "detach": return true;
        case "terminal_input": return typeof q.data === "string";
        case "terminal_reply": return Number.isSafeInteger(q.queryId) && typeof q.data === "string";
        default: return false;
    }
}

export function parseRequest(value: unknown): Request {
    if (!object(value) || typeof value.id !== "string" || !value.id || !valid(value)) {
        throw new Error("Invalid host request");
    }
    return value as Request;
}
