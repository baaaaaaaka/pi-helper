import { resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const entry = process.env.PIH_PI_ENTRY;
if (!entry) throw new Error("Set PIH_PI_ENTRY to the installed Pi package's dist/index.js.");
const entryURL = entry.startsWith("file:") ? new URL(entry) : pathToFileURL(resolve(entry));
export const piEntry = entryURL.href;
export const piCli = process.env.PIH_PI_CLI ?? fileURLToPath(new URL("cli.js", entryURL));
