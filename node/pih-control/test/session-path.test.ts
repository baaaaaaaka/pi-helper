import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { readHeader } from "../src/session-path.ts";

test("leading empty or malformed JSONL lines are allowed before a Pi header", (t) => {
    const root = mkdtempSync(join(tmpdir(), "pih-header-"));
    t.after(() => rmSync(root, { recursive: true }));
    const file = join(root, "session.jsonl");
    writeFileSync(file, '\r\n  \n{truncated\n{"type":"session","id":"legacy","version":1}\n');
    assert.equal(readHeader(file)?.id, "legacy");
    writeFileSync(file, '{"type":"message"}\n{"type":"session","id":"legacy","version":1}\n');
    assert.throws(() => readHeader(file), /Invalid Pi session header/);
});
