import { createRequire } from "node:module";
import { pathToFileURL } from "node:url";
import { InputPausedError } from "../../pih-control/src/submission.ts";
import { withTerminalEnvironment } from "./protocol.ts";
import type { HostEvent, TerminalEnvironment } from "./protocol.ts";
import type { VirtualTerminal } from "./virtual-terminal.ts";

type TuiMode = "fullscreen" | "regular";

type Pi18Tui = {
    ui: { requestRender(force: true): void };
    switchTuiMode(mode: TuiMode, restoreProgress?: boolean, startRenderer?: boolean): boolean;
    shutdown(options?: { fromSignal?: boolean }): Promise<void>;
    handleCtrlZ(): void;
};

type Editor = { getText(): string; getExpandedText?(): string; setText(text: string): void;
    onSubmit?(text: string): unknown };
type Pi18Input = {
    editor: Editor;
    defaultEditor: { onSubmit(text: string): unknown };
    pendingUserInputs: string[];
    compactionQueuedMessages?: unknown[];
    activeSelectorToken?: object;
    showError?(message: string): void;
};

export function restoreDraft(mode: object, text: string) {
    (mode as Pi18Input).editor.setText(text);
}

export function interactiveInput(mode: object, track: <T>(run: () => T) => Promise<Awaited<T>>,
    report?: (event: HostEvent) => void) {
    const input = mode as Pi18Input;
    const submit = input.defaultEditor.onSubmit;
    const submitTracked = async (text: string) => {
        try {
            await track(() => submit.call(input.defaultEditor, text));
        } catch (error) {
            const message = error instanceof Error ? error.message : String(error);
            if (error instanceof InputPausedError && input.editor.getText() === "") input.editor.setText(text);
            if (input.showError) input.showError(message);
            else report?.({ type: "fault", message });
        }
    };
    input.defaultEditor.onSubmit = submitTracked;
    if (input.editor?.onSubmit === submit) input.editor.onSubmit = submitTracked;
    return {
        draft: () => input.editor.getExpandedText?.() ?? input.editor.getText(),
        pending: () => input.pendingUserInputs.length > 0 || (input.compactionQueuedMessages?.length ?? 0) > 0,
        question: () => Boolean(input.activeSelectorToken),
    };
}

export function initialTuiMode(prototype: object): TuiMode {
    const { switchTuiMode, shutdown } = prototype as Partial<Pi18Tui>;
    return typeof switchTuiMode === "function" && typeof shutdown === "function" ? "fullscreen" : "regular";
}

export function controlInteractiveMode(mode: object, detach: () => void, report: (event: HostEvent) => void,
    suspend: () => void) {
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
    if (typeof tui.handleCtrlZ === "function") tui.handleCtrlZ = suspend;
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
    const { detectCapabilities, setCapabilities, setKittyProtocolActive } = await import(pathToFileURL(path).href);
    if (typeof setKittyProtocolActive === "function") terminal.onKittyProtocol = setKittyProtocolActive;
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
