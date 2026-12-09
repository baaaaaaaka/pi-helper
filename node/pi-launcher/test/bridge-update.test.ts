import assert from "node:assert/strict";
import { test } from "node:test";
import { updateCommand } from "../../pih-bridge/src/identity.ts";

test("the bridge update command passes the selected version to pih", async () => {
    const calls: unknown[] = [];
    const messages: string[] = [];
    const extension = {
        registerCommand(name, definition) {
            assert.equal(name, "update");
            calls.push(definition.handler);
        },
        async exec(binary, args) {
            calls.push({ binary, args });
            return { code: 0, stdout: "Pi upgraded: 1.8.0\n", stderr: "" };
        },
    };
    updateCommand(extension as never, "/fixture/pih");
    await calls.shift()("1.8.0", { ui: { notify: (message) => messages.push(message) } });
    assert.deepEqual(calls, [{ binary: "/fixture/pih", args: ["--upgrade-pi", "1.8.0"] }]);
    assert.deepEqual(messages, ["Pi upgraded: 1.8.0"]);
});
