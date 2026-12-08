import { timingSafeEqual } from "node:crypto";
import { lstat } from "node:fs/promises";
import { createServer } from "node:net";
import type { Socket } from "node:net";
import { dirname } from "node:path";
import { Frames, encodeFrame, parseRequest } from "./protocol.ts";
import type { Request, WireEvent } from "./protocol.ts";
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
    authenticated = false;
    private readonly lifetime = new AbortController();
    private pending = 0;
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
            if (this.authenticated || !equalToken(this.token, q.token)) throw new Error("Host authentication failed");
            this.authenticated = true;
            this.send({ type: "response", id: q.id, result: { target: this.host.target } });
            return;
        }
        if (!this.authenticated) throw new Error("Host authentication required");
        if (this.pending >= MAX_PENDING) throw new Error("Too many host socket requests");
        this.pending++;
        void this.host.command(q, this.terminal, this.lifetime.signal).then(
            (result) => this.respond(q, result),
            (error) => this.send({ type: "response", id: q.id, error: String(error) }),
        ).finally(() => { this.pending--; });
    }
}

export async function listen(path: string, token: string, host: Host, stop?: Stop) {
    if (!token) throw new Error("Host capability token is required");
    const directory = await lstat(dirname(path));
    if (!directory.isDirectory() || directory.mode & PRIVATE || directory.uid !== process.getuid?.()) {
        throw new Error("Host socket directory must be private and owned by the current user");
    }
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
        server.listen(path, () => {
            server.off("error", reject);
            resolve();
        });
    });
    server.on("error", (error) => console.error(error.message));
    return {
        broadcast(event: WireEvent) {
            for (const peer of peers.values()) {
                if (peer.authenticated) peer.send(event);
            }
        },
        close() {
            for (const socket of peers.keys()) socket.destroy();
            return new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
        },
    };
}
