import type { HostEvent } from "./protocol.ts";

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
            if (options?.fromSignal) await shutdown.call(tui, options);
            else detach();
        };
    }
    return redraw;
}
