import fs from "node:fs";
import { syncBuiltinESMExports } from "node:module";
import { basename } from "node:path";

const mode = process.env.PIH_FAULT;
const file = process.env.PIH_FAULT_FILE!;
const rename = fs.renameSync;
const write = fs.writeFileSync;
const link = fs.linkSync;
const newer = new Date("2026-01-03T00:00:00Z");

if (mode === "unset-exit-status") {
    process.once("beforeExit", () => { process.exitCode ??= -1; });
}

function pause() {
    fs.writeSync(2, "fixture-publication-barrier\n");
    process.kill(process.pid, "SIGSTOP");
}

fs.renameSync = (source, destination) => {
    if (destination !== file || typeof source !== "string" || !basename(source).startsWith(".pih-stage-")) {
        return rename(source, destination);
    }
    if (mode === "before-publish") pause();
    rename(source, destination);
    if (mode === "after-publish") pause();
};

fs.writeFileSync = (target, data, options) => {
    if (mode === "migration-full" && typeof target === "number" && typeof data === "string" &&
        data.includes("first user")) {
        write(target, data.slice(0, 5), options);
        throw Object.assign(new Error("synthetic ENOSPC"), { code: "ENOSPC" });
    }
    return write(target, data, options);
};

fs.linkSync = (source, destination) => {
    link(source, destination);
    if (mode === "recent-race" && typeof destination === "string" && basename(destination).startsWith("path-")) {
        fs.utimesSync(file, newer, newer);
    }
};

syncBuiltinESMExports();
