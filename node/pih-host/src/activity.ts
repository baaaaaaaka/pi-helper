import type { AgentSession } from "@earendil-works/pi-coding-agent";

export class HostActivity {
    revision = 0;
    lastUsed: number;
    onChange?: () => void;
    private operations = 0;
    private readonly now: () => number;

    constructor(now: () => number) {
        this.now = now;
        this.lastUsed = now();
    }

    touch = () => {
        this.revision++;
        this.lastUsed = this.now();
        this.onChange?.();
    };

    get pending() { return this.operations > 0; }

    track = async <T>(run: () => T): Promise<Awaited<T>> => {
        this.touch();
        this.operations++;
        try {
            return await run();
        } finally {
            this.operations--;
            this.touch();
        }
    };
}

export function sessionActivity(session: AgentSession) {
    const queues = session as unknown as { _pendingCustomMessages: unknown[]; _pendingNextTurnMessages?: unknown[] };
    const runner = session.extensionRunner as unknown as { activeUIPrompt?: object };
    return {
        running: !session.isIdle || session.isRetrying,
        pendingInput: session.pendingMessageCount > 0 || session.hasPendingBashMessages ||
            queues._pendingCustomMessages.length > 0 || session.agent.hasQueuedMessages(),
        nextTurn: (queues._pendingNextTurnMessages?.length ?? 0) > 0,
        question: Boolean(runner.activeUIPrompt),
        shell: session.isBashRunning,
    };
}
