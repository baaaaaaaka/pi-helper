import { pathToFileURL } from "node:url";
import { installEgress } from "./egress.ts";

const { PIH_PI_ENTRY, PIH_CONNECT_PROXY, PIH_PROVIDER_POLICIES } = process.env;
if (!PIH_PI_ENTRY || !PIH_CONNECT_PROXY || !PIH_PROVIDER_POLICIES) {
    throw new Error("The pih egress preload requires the Pi entry, local CONNECT proxy and provider policies");
}
const guard = installEgress(PIH_PI_ENTRY, PIH_CONNECT_PROXY, JSON.parse(PIH_PROVIDER_POLICIES));
try {
    const pi = await import(pathToFileURL(PIH_PI_ENTRY).href);
    guard.attach(pi.ModelRuntime.prototype);
} catch (error) {
    await guard.close();
    throw error;
}
