import { statSync } from "node:fs";
import type { AgentSession, ModelRuntime } from "@earendil-works/pi-coding-agent";

export function fileStamp(file: string) {
    const stat = statSync(file, { bigint: true, throwIfNoEntry: false });
    return stat ? `${stat.ino}:${stat.size}:${stat.mtimeNs}:${stat.ctimeNs}` : "";
}

type CatalogState = { stamp: string; pending?: Promise<void> };

export class ManagedModelCatalog {
    private readonly catalogs = new WeakMap<ModelRuntime, CatalogState>();

    readonly path: string;
    private readonly providers: readonly string[];

    constructor(path: string, providers: readonly string[]) {
        this.path = path;
        this.providers = providers;
    }

    get enabled() { return this.providers.length !== 0; }

    stamp() { return this.enabled ? fileStamp(this.path) : ""; }

    remember(runtime: ModelRuntime, stamp: string) {
        if (this.enabled) this.catalogs.set(runtime, { stamp });
    }

    async refresh(runtime: ModelRuntime, provider: string) {
        const state = this.catalogs.get(runtime);
        // Only providers with an installed egress policy can change in this process.
        if (!state || !this.providers.includes(provider)) return false;
        if (state.pending) {
            await state.pending;
            return true;
        }
        const stamp = this.stamp();
        if (stamp !== state.stamp) {
            state.pending = this.load(runtime, state, stamp).finally(() => { state.pending = undefined; });
            await state.pending;
        }
        return true;
    }

    private async load(runtime: ModelRuntime, state: CatalogState, stamp: string) {
        const result = await runtime.refresh({ providers: [...this.providers], allowNetwork: false });
        if (result.aborted || result.errors.size) throw new Error("Unable to refresh the Pi model catalog", { cause: result.errors });
        state.stamp = stamp;
    }

    refreshBeforePrompt(session: AgentSession) {
        const native = session.prompt.bind(session);
        session.prompt = async (...args) => {
            const current = session.model;
            if (session.isIdle && current && await this.refresh(session.modelRuntime, current.provider) && session.model === current) {
                const updated = session.modelRuntime.getModel(current.provider, current.id);
                if (!updated) throw new Error(`Model no longer available: ${current.provider}/${current.id}`);
                // Updating metadata must preserve the user's selection and its transcript.
                session.agent.state.model = updated;
            }
            return native(...args);
        };
    }
}
