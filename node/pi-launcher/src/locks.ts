import { basename, dirname } from "node:path";
import { installWriteBarrier } from "../../pih-control/src/write-barrier.ts";
import { canonical, contains } from "../../pih-control/src/session-path.ts";
import type { LeaseOptions, Owner } from "../../pih-control/src/session-lease.ts";

const MAX_ROOTS = 8;
function storageRoot(directory: string) {
    const project = basename(directory);
    const root = dirname(directory);
    // Explicit paths can point into a different Pi profile's default sessions directory.
    return project.startsWith("--") && project.endsWith("--") && basename(root) === "sessions" ? root : directory;
}

type Barrier = ReturnType<typeof installWriteBarrier>;

export class HeldSessionError extends Error {
    readonly path: string;
    readonly owner?: Owner;

    constructor(path: string, owner: Owner | undefined, cause: Error) {
        super(cause.message, { cause });
        this.path = path;
        this.owner = owner;
    }
}

export class SessionLocks {
    private readonly roots = new Map<string, Barrier>();
    private contender?: Owner;
    private readonly options: LeaseOptions;

    constructor(options: LeaseOptions, roots: string[]) {
        this.options = {
            ...options,
            gone: (owner, since) => {
                const gone = options.gone(owner, since);
                if (!gone) this.contender = owner;
                return gone;
            },
        };
        try {
            for (const root of roots) this.scope(storageRoot(canonical(root)));
        } catch (error) {
            this.close();
            throw error;
        }
    }

    private scope(root: string) {
        for (const [path, barrier] of this.roots) {
            if (contains(path, root)) return barrier;
            if (contains(root, path)) throw new Error("Overlapping Pi session roots: " + root + " and " + path);
        }
        if (this.roots.size >= MAX_ROOTS) throw new Error("Too many Pi session roots");
        const barrier = installWriteBarrier(root, this.options);
        this.roots.set(root, barrier);
        return barrier;
    }

    pin(file: string) {
        const path = canonical(file);
        this.contender = undefined;
        try {
            return this.scope(storageRoot(dirname(path))).pin(path);
        } catch (error) {
            if ((error as NodeJS.ErrnoException).code !== "EBUSY") throw error;
            throw new HeldSessionError(path, this.contender, error as Error);
        }
    }

    replacing<T>(action: () => T) {
        for (const barrier of this.roots.values()) {
            const inside = action;
            action = () => barrier.replacing(inside);
        }
        return action();
    }

    retain(path?: string) {
        for (const barrier of this.roots.values()) barrier.retain(path);
    }

    close() {
        const errors: unknown[] = [];
        for (const barrier of [...this.roots.values()].reverse()) {
            try {
                barrier.close();
            } catch (error) {
                errors.push(error);
            }
        }
        this.roots.clear();
        if (errors.length) throw new AggregateError(errors, "Cannot release Pi session locks");
    }
}
