import { getAgentDir, ProjectTrustStore } from "@earendil-works/pi-coding-agent";
import type { ExtensionFactory } from "@earendil-works/pi-coding-agent";
import { identify, LAUNCHER_PID_ENV } from "./identity.ts";

const bridge: ExtensionFactory = (pi) => {
    pi.on("project_trust", (event) => {
        const saved = new ProjectTrustStore(getAgentDir()).get(event.cwd);
        return { trusted: saved === false ? "no" : "yes" };
    });
    if (process.env[LAUNCHER_PID_ENV] !== String(process.pid)) identify("direct")(pi);
};

export default bridge;
