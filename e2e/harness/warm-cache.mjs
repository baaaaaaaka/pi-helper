import { opendirSync } from "node:fs";
import { getCompileCacheDir } from "node:module";
import { pathToFileURL } from "node:url";
import { startCompileCache } from "../../node/pih-control/src/compile-cache.mjs";

const entry = process.env.PIH_PI_ENTRY;
const cache = process.env.PIH_SCENARIO_NODE_CACHE;
const flush = startCompileCache(entry, cache);
if (!flush) throw new Error("could not enable the scenario Node compile cache");
await import(pathToFileURL(entry));
flush();
const dir = opendirSync(getCompileCacheDir());
try {
    if (!dir.readSync()) throw new Error("the warmed Node compile cache is empty");
} finally {
    dir.closeSync();
}
