import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { flushCompileCache } from "node:module";

const [entry, cwd, agentDir, limit] = process.argv.slice(1);
const pi = await import(pathToFileURL(entry));
flushCompileCache();
const maxModels = 20_000;

async function list() {
    const projectTrusted = new pi.ProjectTrustStore(agentDir).get(cwd) ?? true;
    const settingsManager = pi.SettingsManager.create(cwd, agentDir, { projectTrusted });
    const modelRuntime = await pi.ModelRuntime.create({
        authPath: join(agentDir, "auth.json"), modelsPath: join(agentDir, "models.json"), refreshOnCreate: false,
    });
    await pi.createAgentSessionServices({
        cwd, agentDir, settingsManager, modelRuntime,
        resourceLoaderOptions: { packageCommandOutput: "capture" },
    });
    // Services already refreshed availability after registering extension providers.
    const models = modelRuntime.getError() ? await modelRuntime.getAvailable() : modelRuntime.getAvailableSnapshot();
    if (models.length > maxModels) throw new Error("Pi model registry exceeded model limit");
    const provider = settingsManager.getDefaultProvider();
    const modelId = settingsManager.getDefaultModel();
    const getLevels = pi.AgentSession.prototype.getAvailableThinkingLevels;
    return models.map((model) => {
        const efforts = getLevels.call({ model });
        const preferred = settingsManager.getModelThinkingLevel(model.provider, model.id) ??
            settingsManager.getDefaultThinkingLevel();
        return { ID: model.provider + "/" + model.id, DisplayName: model.name, ContextWindow: model.contextWindow,
            Default: model.provider === provider && model.id === modelId, Efforts: efforts,
            Effort: efforts.includes(preferred) ? preferred : efforts[0] };
    });
}

// Only the Go adapter owns stdin. It sends one byte and reads one response
// before requesting another listing, so no requests accumulate in the pipe.
let remaining = Number(limit);
for await (const request of process.stdin) {
    if (remaining-- <= 0 || request.length !== 1 || request[0] !== 10) throw new Error("Invalid model registry request");
    let reply;
    try {
        reply = { models: await list() };
    } catch (error) {
        reply = { error: String(error) };
    }
    process.stdout.write(JSON.stringify(reply) + "\n");
    if (remaining === 0) break;
}
