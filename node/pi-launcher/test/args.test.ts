import assert from "node:assert/strict";
import { test } from "node:test";
import { parseArgs } from "./fixture.ts";
import { forRestart, forSession, forTrust } from "../src/args.ts";

test("session rewrite preserves flag-like values and messages", () => {
    const args = ["--system-prompt", "-c", "--mode", "rpc", "--name", "-r",
        "-r", "--session-dir", "/project/sessions", "--", "--session", "literal"];
    const result = forSession(args, "/project/sessions/target.jsonl");
    const parsed = parseArgs(result);
    assert.equal(parsed.session, "/project/sessions/target.jsonl");
    assert.equal(parsed.resume, undefined);
    assert.equal(parsed.continue, undefined);
    assert.equal(parsed.systemPrompt, "-c");
    assert.equal(parsed.name, "-r");
    assert.deepEqual(parsed.messages, ["--session", "literal"]);
});

test("explicit resolved trust precedes the end of options", () => {
    const result = forTrust(["--system-prompt", "--approve", "--approve", "--", "--approve"], "deny");
    const parsed = parseArgs(result);
    assert.equal(parsed.projectTrustOverride, false);
    assert.equal(parsed.systemPrompt, "--approve");
    assert.deepEqual(parsed.resumeFlags, ["--no-approve", "--system-prompt", "--approve"]);
    assert.deepEqual(parsed.messages, ["--approve"]);
});

test("restart retains the runtime options and drops one-time input", () => {
    const args = ["--no-extensions", "--model", "fake/probe", "--mode", "rpc", "--name", "first",
        "--no-approve", "--session", "old.jsonl", "startup prompt", "@fixture.txt", "--", "literal"];
    const next = parseArgs(forRestart(args, "/target.jsonl", "/sessions"));
    assert.equal(next.session, "/target.jsonl");
    assert.equal(next.sessionDir, "/sessions");
    assert.equal(next.model, "fake/probe");
    assert.equal(next.mode, "rpc");
    assert.equal(next.noExtensions, true);
    assert.equal(next.name, undefined);
    assert.equal(next.projectTrustOverride, undefined);
    assert.deepEqual(next.fileArgs, []);
    assert.deepEqual(next.messages, []);
});
