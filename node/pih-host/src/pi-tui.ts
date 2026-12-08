import type { InteractiveMode } from "@earendil-works/pi-coding-agent";

type Pi18Tui = {
    ui: { requestRender(force: true): void };
    switchTuiMode(mode: string, ...args: unknown[]): boolean;
    shutdown(options?: { fromSignal?: boolean }): Promise<void>;
};

export function controlInteractiveMode(mode: InteractiveMode, detach: () => void) {
    const tui = mode as unknown as Pi18Tui;
    if (typeof tui.switchTuiMode !== "function" || typeof tui.ui?.requestRender !== "function" ||
        typeof tui.shutdown !== "function") {
        throw new Error("Installed Pi has no compatible fullscreen control");
    }
    const switchMode = tui.switchTuiMode.bind(mode);
    const shutdown = tui.shutdown.bind(mode);
    // Blocking this through SettingsManager would be too late. Pi switches
    // renderers before it writes the setting.
    tui.switchTuiMode = (value, ...args) => value === "fullscreen" && switchMode(value, ...args);
    tui.shutdown = async (options) => {
        if (options?.fromSignal) await shutdown(options);
        else detach();
    };
    return () => tui.ui.requestRender(true);
}
