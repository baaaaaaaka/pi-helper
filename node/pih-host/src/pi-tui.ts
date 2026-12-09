import { createRequire } from "node:module";
import { pathToFileURL } from "node:url";
import { withTerminalEnvironment } from "./protocol.ts";
import type { HostEvent, TerminalEnvironment } from "./protocol.ts";
import type { VirtualTerminal } from "./virtual-terminal.ts";

type TuiMode = "fullscreen" | "regular";

type Pi18Tui = {
    ui: { requestRender(force: true): void };
    switchTuiMode(mode: TuiMode, restoreProgress?: boolean, startRenderer?: boolean): boolean;
    shutdown(options?: { fromSignal?: boolean }): Promise<void>;
};

type Editor = { getText(): string; getExpandedText?(): string; setText(text: string): void };
type Pi18Input = {
    editor: Editor;
    defaultEditor: { onSubmit(text: string): unknown };
    pendingUserInputs: string[];
    activeSelectorToken?: object;
};

export function interactiveInput(mode: object, track: <T>(run: () => T) => Promise<Awaited<T>>) {
    const input = mode as Pi18Input;
    const submit = input.defaultEditor.onSubmit;
    input.defaultEditor.onSubmit = (text) => track(() => submit.call(input.defaultEditor, text));
    return {
        draft: () => input.editor.getExpandedText?.() ?? input.editor.getText(),
        restore: (text: string) => input.editor.setText(text),
        pending: () => input.pendingUserInputs.length > 0,
        question: () => Boolean(input.activeSelectorToken),
    };
}

export function initialTuiMode(prototype: object): TuiMode {
    const { switchTuiMode, shutdown } = prototype as Partial<Pi18Tui>;
    return typeof switchTuiMode === "function" && typeof shutdown === "function" ? "fullscreen" : "regular";
}

export function controlInteractiveMode(mode: object, detach: () => void, report: (event: HostEvent) => void) {
    const tui = mode as Partial<Pi18Tui>;
    const { switchTuiMode, shutdown, ui } = tui;
    const redraw = typeof ui?.requestRender === "function" ? () => ui.requestRender(true) : undefined;
    if (typeof switchTuiMode === "function" && typeof shutdown === "function" && redraw) {
        // Pi switches renderers before it writes the setting.
        tui.switchTuiMode = (value, ...args) => value === "fullscreen" && switchTuiMode.call(tui, value, ...args);
    } else {
        report({ type: "fault", message: "fullscreen-pin unavailable" });
    }
    if (typeof shutdown === "function") {
        tui.shutdown = async (options) => {
            detach();
            await shutdown.call(tui, options);
        };
    }
    return redraw;
}

type Reconfigurable = {
    ui: {
        stop(options: { preserveScreen: true }): void;
        start(): void;
        invalidate(): void;
    };
    settingsManager: { getTerminalCapabilityOverrides(): Record<string, unknown> };
    themeController: { applyFromSettings(): void };
};

export async function terminalRefresh(mode: object, terminal: VirtualTerminal, piEntry: string) {
    const { ui, settingsManager, themeController } = mode as Partial<Reconfigurable>;
    if (typeof ui?.stop !== "function" || typeof ui.start !== "function" || typeof ui.invalidate !== "function") return;
    const path = createRequire(piEntry).resolve("@earendil-works/pi-tui");
    const { detectCapabilities, setCapabilities } = await import(pathToFileURL(path).href);
    if (typeof detectCapabilities !== "function" || typeof setCapabilities !== "function") return;
    return (environment: TerminalEnvironment) => withTerminalEnvironment(environment, () => {
        // Keep the existing alternate screen while Pi resets its renderer and reissues terminal queries.
        terminal.silence(() => ui.stop({ preserveScreen: true }));
        setCapabilities({ ...detectCapabilities(() => false), ...settingsManager?.getTerminalCapabilityOverrides?.() });
        ui.invalidate();
        ui.start();
        themeController?.applyFromSettings();
    });
}
