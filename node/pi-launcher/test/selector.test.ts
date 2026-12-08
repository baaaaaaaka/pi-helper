import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { sessionLeaseKey } from "../../pih-control/src/session-lease.ts";
import { DEADLINE } from "../../pih-host/test/fixture.ts";
import { fixture, held, screen, transcript } from "./fixture.ts";

test("P1-16 startup selector applies --name only after pinning the selected file", { timeout: DEADLINE }, async (t) => {
    const f = await fixture(t);
    await mkdir(dirname(f.path), { recursive: true });
    const id = randomUUID();
    const data = transcript(f.cwd, id, 3, "PickableTitle").trimEnd();
    await writeFile(f.path, data);
    const lease = held(f, "id", sessionLeaseKey(f.path, id));
    const blocked = screen(f, ["-r", "--session-dir", dirname(f.path), "--name", "BlockedRename"]);
    try {
        await blocked.waitFor("PickableTitle");
        blocked.write("\r");
        assert.equal((await blocked.done)[0], 1);
        assert.match(blocked.text(), /Session write lease is held/);
        assert.equal(await readFile(f.path, "utf8"), data);
    } finally {
        lease.release();
    }
    const permitted = screen(f, ["-r", "--session-dir", dirname(f.path), "--name", "PermittedRename"]);
    await permitted.waitFor("PickableTitle");
    permitted.write("\r");
    await permitted.waitFor("first user");
    permitted.write("/quit\r");
    assert.equal((await permitted.done)[0], 0);
    assert.match(await readFile(f.path, "utf8"), /PermittedRename/);
});

test("P1-16 native /resume selector cannot rename or delete another writer's session",
    { timeout: DEADLINE }, async (t) => {
        const f = await fixture(t);
        await mkdir(dirname(f.path), { recursive: true });
        const target = join(dirname(f.path), "held.jsonl");
        const id = randomUUID();
        const data = transcript(f.cwd, id, 3, "HeldTitle").trimEnd();
        await writeFile(target, data);
        await writeFile(f.path, transcript(f.cwd, randomUUID(), 3, "ActiveTitle"));
        const lease = held(f, "id", sessionLeaseKey(target, id));
        f.cleanup(async () => lease.release());
        const io = screen(f, ["--session", f.path, "--session-dir", dirname(f.path)]);
        let waiting = "initial frame";
        t.after(() => {
            if (waiting) t.diagnostic(waiting + ": " + io.text().slice(-4_096));
        });
        await io.waitFor("first user");
        io.write("/resume\r");
        waiting = "session list";
        await io.waitFor("HeldTitle");
        io.write("HeldTitle");
        io.write("\x12");
        waiting = "rename editor";
        await io.waitFor("Rename Session");
        io.write("AttemptedRename\r");
        waiting = "rename failure";
        await io.waitFor("lease is held");
        io.write("\x04");
        waiting = "delete confirmation";
        await io.waitFor("Delete session?");
        io.write("\r");
        waiting = "delete failure";
        await io.waitFor("Failed to delete");
        assert.equal(await readFile(target, "utf8"), data);
        waiting = "";
    });
