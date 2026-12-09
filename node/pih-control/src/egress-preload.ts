import { installEgress } from "./egress.ts";
import { startCompileCache } from "./compile-cache.mjs";
import { piEntryURL } from "./pi-entry.ts";

const { PIH_PI_ENTRY, PIH_CONNECT_PROXY, PIH_PROVIDER_POLICIES } = process.env;
if (!PIH_PI_ENTRY || !PIH_CONNECT_PROXY || !PIH_PROVIDER_POLICIES) {
    throw new Error("The pih egress preload requires the Pi entry, local CONNECT proxy and provider policies");
}
const entry = piEntryURL(PIH_PI_ENTRY).href;
export const flushCompileCache = startCompileCache(entry);
const guard = installEgress(entry, PIH_CONNECT_PROXY, JSON.parse(PIH_PROVIDER_POLICIES));
try {
    const pi = await import(entry);
    guard.attach(pi.ModelRuntime.prototype);
} catch (error) {
    await guard.close();
    throw error;
}
