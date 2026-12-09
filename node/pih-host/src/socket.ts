import { createHmac, timingSafeEqual } from "node:crypto";
import { lstat, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import type { AddressInfo, ListenOptions, Socket } from "node:net";
import { dirname } from "node:path";
import { Frames, encodeFrame, parseRequest } from "./protocol.ts";
import type { Request, SessionTarget, WireEvent } from "./protocol.ts";
import type { createHost } from "./host.ts";
import type { TerminalClient } from "./virtual-terminal.ts";

const MAX_PEERS = 8;
const MAX_PENDING = 128;
const MAX_BUFFERED = 2 * 1024 * 1024;
const PRIVATE = 0o077;

type Host = Awaited<ReturnType<typeof createHost>>;
type Stop = (flushed: Promise<void>) => void;

function equalToken(expected: Buffer, offered: string) {
    const candidate = Buffer.from(offered);
    return candidate.length === expected.length && timingSafeEqual(candidate, expected);
}

class Peer {
    authenticatedTarget?: SessionTarget;
    private readonly lifetime = new AbortController();
    private pending = 0;
    private upgradePeer = false;
    private readonly socket: Socket;
    private readonly host: Host;
    private readonly token: Buffer;
    private readonly stop?: Stop;

    constructor(socket: Socket, host: Host, token: Buffer, stop?: Stop) {
        this.socket = socket;
        this.host = host;
        this.token = token;
        this.stop = stop;
        const frames = new Frames((value) => this.onRequest(parseRequest(value)));
        socket.on("data", (data) => {
            try {
                frames.push(data);
            } catch (error) {
                socket.destroy(error as Error);
            }
        });
        socket.on("error", (error) => console.error(error.message));
        socket.on("close", () => {
            this.lifetime.abort();
            if (host.terminal.isAttached(this.terminal)) host.terminal.detach("detach");
        });
    }

    readonly terminal: TerminalClient = (event) => this.send(event);

    send(event: WireEvent, flushed?: () => void) {
        if (this.socket.destroyed) return false;
        if (this.socket.writableLength > MAX_BUFFERED) {
            this.socket.destroy(new Error("Host socket output exceeded buffer limit"));
            return false;
        }
        try {
            this.socket.write(encodeFrame(event), flushed);
            return true;
        } catch (error) {
            this.socket.destroy(error as Error);
            return false;
        }
    }

    broadcast(event: WireEvent) {
        if (this.authenticatedTarget && !this.upgradePeer) this.send(event);
    }

    private respond(q: Request, result: unknown) {
        const response = { type: "response", id: q.id, result } as const;
        if (q.type !== "save_and_stop" || (result as { status: string }).status !== "stopping" || !this.stop) {
            this.send(response);
            return;
        }
        const flushed = new Promise<void>((resolve) => {
            if (!this.send(response, resolve)) resolve();
        });
        this.stop(flushed);
    }

    private onRequest(q: Request) {
        if (q.type === "hello") {
            if (this.authenticatedTarget || !equalToken(this.token, q.token)) throw new Error("Host authentication failed");
            this.authenticatedTarget = this.host.target;
            this.send({ type: "response", id: q.id, result: { target: this.authenticatedTarget } });
            return;
        }
        if (!this.authenticatedTarget) throw new Error("Host authentication required");
        if (q.type === "attach") {
            const target = q.target ?? this.authenticatedTarget;
            if (target.path !== this.authenticatedTarget.path || target.id !== this.authenticatedTarget.id ||
                target.path !== this.host.target.path || target.id !== this.host.target.id) {
                this.send({ type: "response", id: q.id, error: "Session target changed" });
                return;
            }
            q = { ...q, target };
        }
        if (this.pending >= MAX_PENDING) throw new Error("Too many host socket requests");
        this.pending++;
        // This connection only holds the pause while other clients drain.
        if (q.type === "pause_input") this.upgradePeer = true;
        void this.host.command(q, this.terminal, this.lifetime.signal).then(
            (result) => this.respond(q, result),
            (error) => this.send({ type: "response", id: q.id, error: String(error) }),
        ).finally(() => { this.pending--; });
    }
}

export async function listen(path: string, token: string, host: Host, stop?: Stop) {
    if (!token) throw new Error("Host capability token is required");
    const directory = await lstat(dirname(path));
    const uid = process.getuid?.();
    if (!directory.isDirectory() || (uid !== undefined && (directory.mode & PRIVATE || directory.uid !== uid))) {
        throw new Error("Host socket directory must be private and owned by the current user");
    }
    const transport: ListenOptions = uid === undefined ? { host: "127.0.0.1", port: 0 } : { path };
    const secret = Buffer.from(token);
    const peers = new Map<Socket, Peer>();
    const server = createServer((socket) => {
        if (peers.size >= MAX_PEERS) {
            socket.destroy();
            return;
        }
        peers.set(socket, new Peer(socket, host, secret, stop));
        socket.on("close", () => { peers.delete(socket); });
    });
    await new Promise<void>((resolve, reject) => {
        server.once("error", reject);
        server.listen(transport, () => {
            server.off("error", reject);
            resolve();
        });
    });
    server.on("error", (error) => console.error(error.message));
    if (uid === undefined) {
        try {
            const port = String((server.address() as AddressInfo).port);
            // Authenticate the descriptor before the client sends its bearer token over TCP.
            const signature = createHmac("sha256", secret).update(port).digest("hex");
            await writeFile(path, port + "\n" + signature, { flag: "wx", mode: 0o600 });
        } catch (error) {
            for (const socket of peers.keys()) socket.destroy();
            await new Promise<void>((resolve) => server.close(() => resolve()));
            throw error;
        }
    }
    return {
        broadcast(event: WireEvent) {
            for (const peer of peers.values()) peer.broadcast(event);
        },
        close() {
            for (const socket of peers.keys()) socket.destroy();
            return new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
        },
    };
}
