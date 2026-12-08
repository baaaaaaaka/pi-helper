import { pathToFileURL } from "node:url";

export function piEntryURL(entry: string): URL {
    return entry.startsWith("file:") ? new URL(entry) : pathToFileURL(entry);
}
