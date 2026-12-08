import { homedir } from "node:os";
import { join } from "node:path";

const dist = join(homedir(), ".local/share/pih-dev/pi-1.8.0/lib/node_modules/@earendil-works/pi-coding-agent/dist");
export const piEntry = process.env.PIH_PI_ENTRY ?? join(dist, "index.js");
export const piCli = process.env.PIH_PI_CLI ?? join(dist, "cli.js");
