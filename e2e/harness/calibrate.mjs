import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";

const shaBlocks = 1024;
const shaBlockBytes = 256 * 1024;
const jsonRows = 32;
const jsonRounds = 20_000;
const importTimeoutMillis = 30_000;
const importOutputBytes = 1024;
const reference = { sha256_us: 100_332, json_us: 172_558, pi_import_us: 556_902 };

function elapsedCPU(start) {
    const { user, system } = process.cpuUsage(start);
    return user + system;
}

function hashCPU() {
    const block = Buffer.alloc(shaBlockBytes, 0x5a);
    const start = process.cpuUsage();
    const hash = createHash("sha256");
    for (let i = 0; i < shaBlocks; i++) hash.update(block);
    hash.digest();
    return elapsedCPU(start);
}

function jsonCPU() {
    const data = Array.from({ length: jsonRows }, (_, id) => ({
        id, role: "assistant", text: "a fixed response with an escaped newline\n", final: true,
    }));
    const start = process.cpuUsage();
    for (let i = 0; i < jsonRounds; i++) JSON.parse(JSON.stringify(data));
    return elapsedCPU(start);
}

function piImportCPU() {
    const code = `
        import { pathToFileURL } from "node:url";
        await import(pathToFileURL(process.env.PIH_PI_ENTRY));
        const { user, system } = process.cpuUsage();
        process.stdout.write(String(user + system));
    `;
    return Number(execFileSync(process.execPath, [
        "--memory-reducer-gc-count=1", "--input-type=module", "-e", code,
    ], {
        env: { ...process.env, PI_OFFLINE: "1", NODE_DISABLE_COMPILE_CACHE: "1", NODE_OPTIONS: "" },
        encoding: "utf8",
        maxBuffer: importOutputBytes,
        timeout: importTimeoutMillis,
        stdio: ["ignore", "pipe", "inherit"],
    }));
}

const measured = { sha256_us: hashCPU(), json_us: jsonCPU(), pi_import_us: piImportCPU() };
const values = Object.values(measured);
if (values.some((value) => !Number.isSafeInteger(value) || value <= 0)) {
    throw new Error("invalid CPU calibration measurements: " + JSON.stringify(measured));
}
const sum = (values) => values.reduce((a, b) => a + b, 0);
const k = Math.max(1, sum(values) / sum(Object.values(reference)));
console.error("E2E-CPU-CALIBRATION " + JSON.stringify({ measured, reference, k }));
console.log(k);
