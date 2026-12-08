import { fileURLToPath } from "node:url";
import { piEntryURL } from "../../pih-control/src/pi-entry.ts";

const entry = process.env.PIH_PI_ENTRY;
if (!entry) throw new Error("Set PIH_PI_ENTRY to the installed Pi package's dist/index.js.");
const entryURL = piEntryURL(entry);
const cli = process.env.PIH_PI_CLI;
export const piEntry = entryURL.href;
export const piCli = fileURLToPath(cli === undefined ? new URL("cli.js", entryURL) : piEntryURL(cli));
