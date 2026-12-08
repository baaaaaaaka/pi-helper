import { pathToFileURL } from "node:url";

const [entry, cwd, agentDir] = process.argv.slice(1);
const pi = await import(pathToFileURL(entry));
const projectTrusted = new pi.ProjectTrustStore(agentDir).get(cwd) ?? true;
const settingsManager = pi.SettingsManager.create(cwd, agentDir, { projectTrusted });
const { modelRuntime } = await pi.createAgentSessionServices({
    cwd, agentDir, settingsManager,
    resourceLoaderOptions: { packageCommandOutput: "capture" },
});
const models = await modelRuntime.getAvailable();
const maxModels = 20_000;
if (models.length > maxModels) throw new Error("Pi model registry exceeded model limit");
const provider = settingsManager.getDefaultProvider();
const modelId = settingsManager.getDefaultModel();
const getLevels = pi.AgentSession.prototype.getAvailableThinkingLevels;
process.stdout.write(JSON.stringify(models.map((model) => {
    const efforts = getLevels.call({ model });
    const preferred = settingsManager.getModelThinkingLevel(model.provider, model.id) ??
        settingsManager.getDefaultThinkingLevel();
    return { ID: model.provider + "/" + model.id, DisplayName: model.name, ContextWindow: model.contextWindow,
        Default: model.provider === provider && model.id === modelId, Efforts: efforts,
        Effort: efforts.includes(preferred) ? preferred : efforts[0] };
})));
