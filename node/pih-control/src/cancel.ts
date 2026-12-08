type Turn = { inputId: string; text: string };

const USAGE = "usage: `helper cancel last`, `helper cancel queued`, `helper cancel running`, `helper cancel all`, `helper cancel <turn-id>`, or `!cancel <turn-id>`\n\nThese commands apply to this Work chat.";
const NONE = "no running or queued turn is available to cancel in this session.";
const MAX_PROMPT_RUNES = 180;

function promptLine(text: string) {
    const line = text.trim().replace(/\s+/g, " ").replaceAll("`", "'");
    const runes = Array.from(line);
    return runes.length > MAX_PROMPT_RUNES ? runes.slice(0, MAX_PROMPT_RUNES - 1).join("").trimEnd() + "…" : line;
}

function prompts(turns: Turn[]) {
    return turns.map((turn, index) => (index + 1) + ". " +
        (promptLine(turn.text) || "Prompt unavailable for `" + turn.inputId + "`"));
}

function replyOne(turn: Turn, state: "running" | "queued", queued: Turn[]) {
    const action = state === "running" ? "cancel requested for running turn" : "turn canceled";
    const label = state === "running" ? "**Prompt being canceled:**" : "**Canceled prompt:**";
    const lines = [action + ": `" + turn.inputId + "`"];
    const prompt = promptLine(turn.text);
    if (prompt) lines.push("", label, prompt);
    const rest = queued.filter((item) => item.inputId !== turn.inputId);
    if (rest.length) lines.push("", "**Still queued:**", ...prompts(rest));
    else lines.push("", "No other prompts are queued.");
    return lines.join("\n");
}

function all(queued: Turn[], running: Turn | undefined) {
    if (!queued.length && !running) return { queued: [], reply: NONE };
    const lines = ["cancel all requested for this Work chat."];
    if (running) lines.push("", "**Running requests cancel requested:**", ...prompts([running]));
    if (queued.length) lines.push("", "**Queued requests canceled:**", ...prompts(queued));
    lines.push("", "No queued prompts remain.");
    return { queued: queued.map((item) => item.inputId), running: running?.inputId, reply: lines.join("\n") };
}

// Selection order and Work chat text follow cxp internal/core/engine/turncmds.go.
export function selectCancel(arg: string, queued: Turn[], running?: Turn, cancelled?: ReadonlySet<string>) {
    const selector = arg.trim().toLowerCase();
    let target: Turn | undefined;
    let empty = NONE;
    switch (selector) {
        case "all": return all(queued, running);
        case "":
            empty = "Nothing to cancel: no request is running or queued.\n\n" + USAGE;
        case "last":
            target = queued.at(-1) ?? running;
            break;
        case "queued":
            target = queued.at(-1);
            empty = "no queued turn is available to cancel in this session.";
            break;
        case "running":
            target = running;
            empty = "no running turn is available to cancel in this session.";
            break;
        default: {
            const ref = selector.replace(/^[`'"]+|[`'"]+$/g, "").replace(/^(?:turn[-:_]|#)(?=\d+$)/, "turn-");
            const id = /^\d+$/.test(ref) ? "turn-" + ref : ref;
            target = [running, ...queued].find((item) => item?.inputId.toLowerCase() === id);
            empty = cancelled?.has(id) ? "turn " + id + " is canceled and cannot be canceled." :
                "turn not found in this session: " + arg.trim();
        }
    }
    if (!target) return { queued: [], reply: empty };
    const reply = replyOne(target, target === running ? "running" : "queued", queued);
    return target === running ? { queued: [], running: target.inputId, reply } : { queued: [target.inputId], reply };
}
