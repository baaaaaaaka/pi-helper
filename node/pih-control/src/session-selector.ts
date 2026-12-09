type RenameSelector = {
    confirmRename(value: string): Promise<void>;
    header: { setStatusMessage(message: { type: "error"; message: string }, duration: number): void };
    requestRender(): void;
};

const SELECTOR_ERROR_MS = 3_000;

export function protectRename(prototype: object) {
    const selector = prototype as RenameSelector;
    const rename = selector.confirmRename;
    if (typeof rename !== "function") return () => {};
    // Pi 1.8 invokes the async rename callback without observing its rejection.
    selector.confirmRename = async function (value) {
        try {
            await rename.call(this, value);
        } catch (error) {
            this.header.setStatusMessage({ type: "error", message: String(error) }, SELECTOR_ERROR_MS);
            this.requestRender();
        }
    };
    return () => { selector.confirmRename = rename; };
}
