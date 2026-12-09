import { join } from "node:path";
import { pathToFileURL } from "node:url";

const [entry, agentDir, action, provider, modelID, level] = process.argv.slice(1);
const pi = await import(pathToFileURL(entry));
const cwd = process.cwd();
const projectTrusted = new pi.ProjectTrustStore(agentDir).get(cwd) ?? true;
const settingsManager = pi.SettingsManager.create(cwd, agentDir, { projectTrusted });
const reportSettingsError = () => {
    const [failure] = settingsManager.drainErrors();
    if (failure) throw failure.error;
};
reportSettingsError();

const current = settingsManager.getGlobalSettings();
if (action === "save") {
    if (!current.defaultModel) {
        // Pi snapshots pending fields for each save. Publish the model last so
        // an interrupted first save leaves default selection available.
        settingsManager.setDefaultThinkingLevel(level);
        settingsManager.setDefaultModelAndProvider(provider, modelID);
        await settingsManager.flush();
        reportSettingsError();
    }
} else if (action === "probe-key") {
    await probeKey(modelID, provider);
} else if (action === "teams-inspect" && current.defaultModel) {
    process.stdout.write(JSON.stringify({ DefaultModel: true }));
} else {
    const modelRuntime = await pi.ModelRuntime.create({
        authPath: join(agentDir, "auth.json"), modelsPath: join(agentDir, "models.json"), refreshOnCreate: false,
    });
    await pi.createAgentSessionServices({
        cwd, agentDir, settingsManager, modelRuntime,
        resourceLoaderOptions: { packageCommandOutput: "capture" },
    });
    // Services already refreshed availability after registering extension providers.
    const models = modelRuntime.getError() ? await modelRuntime.getAvailable() : modelRuntime.getAvailableSnapshot();
    const providers = modelRuntime.getProviders();
    const maxChoices = 20_000;
    if (models.length > maxChoices || providers.length > maxChoices) throw new Error("Pi registry exceeded setup limit");
    const getLevels = pi.AgentSession.prototype.getAvailableThinkingLevels;
    const modelsForSetup = models.map(model => ({
        Provider: model.provider,
        ID: model.id,
        Levels: getLevels.call({ model }),
        Preferred: current.defaultThinkingLevel ?? "medium",
    })).sort((a, b) => a.Provider.localeCompare(b.Provider) || a.ID.localeCompare(b.ID));
    const providersForLogin = providers.flatMap(p => {
        const choices = [];
        if (p.auth.oauth) choices.push({ ID: p.id, Name: p.name + " account" });
        if (p.auth.apiKey?.login) choices.push({ ID: p.id, Name: p.name + " API key", APIKey: true });
        return choices;
    }).sort((a, b) => a.ID.localeCompare(b.ID));
    process.stdout.write(JSON.stringify({
        Models: modelsForSetup, Providers: providersForLogin, DefaultModel: Boolean(current.defaultModel),
    }));
}

// Set the status before Node runs exit handlers, after SDK writes finish.
process.exitCode ??= 0;

async function probeKey(authPath, provider) {
    const modelRuntime = await pi.ModelRuntime.create({
        authPath, modelsPath: join(agentDir, "models.json"), refreshOnCreate: false,
    });
    const probeDeadline = AbortSignal.timeout(25_000);
    const available = await modelRuntime.getAvailable(provider, { signal: probeDeadline });
    const maxProbes = 16;
    const maxModels = 20_000;
    if (available.length > maxModels) throw new Error("Pi registry exceeded setup limit");
    const models = available.filter(model => model.provider === provider && (model.kind ?? "chat") === "chat");
    if (!models.length) throw new Error("Pi found no chat model for the selected provider");
    for (const model of models.slice(0, maxProbes)) {
        if (probeDeadline.aborted) break;
        const signal = AbortSignal.any([probeDeadline, AbortSignal.timeout(15_000)]);
        if (await probeModel(modelRuntime, model, signal)) return;
    }
    throw new Error("Pi could not complete a request with the supplied API key");
}

async function probeModel(runtime, model, signal) {
    try {
        const result = await runtime.completeSimple(model, {
            messages: [{ role: "user", content: "Reply OK", timestamp: Date.now() }],
        }, { maxTokens: 8, signal });
        return result.stopReason !== "error" && result.stopReason !== "aborted";
    } catch {
        // Provider error bodies can contain the key used for the probe.
        return false;
    }
}
