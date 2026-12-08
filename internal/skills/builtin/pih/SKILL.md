---
name: pih
description: "Operate installed pih/pi-helper: SSH/proxy profiles, Teams, delegation, upgrades, operational Pi history, and pih-managed skills. Exclude conceptual history, skill authoring, source changes, and unrelated scheduler/GPU work."
---

# pih

Use `pih` (or `pi-helper`). In Teams turns use the supplied installation entry:
POSIX shells: `"$PIH_CLI_PATH" teams read --help`;
PowerShell: `& $env:PIH_CLI_PATH teams read --help`.
Quote the path because it may contain spaces. A managed helper supplies its
own stable entry; each invocation selects that installation's current confirmed
runtime, which can be newer than the running helper. Service PATH may select
another installation. If the supplied entry is missing or cannot run, report the
path and error; do not guess a version-directory binary or another PATH entry.

Trigger for installed pih operations, even if they do not name pih:
Teams helper/control/work chats, cross-machine delegation, SSH/proxy profiles,
upgrades, operational Pi history through the pih CLI/store, or
pih-managed skill operations (install-builtin, list, add, sync,
doctor, push, or remove). Do not trigger for conceptual history, generic skill
authoring, source changes, or unrelated GPU/scheduler work.

For a Teams conversation/message link, reading discussion context, finding a
message, or downloading a Teams attachment, load `references/teams-read.md`.
Use `pih teams read`, `search`, and `fetch` with the current read identity.
Choose history/replies explicitly for the user's objective; these commands do
not require a running helper and do not send messages or change session bindings.

Read live help: `pih --help`, `pih <command> --help`, and `pih <command> <subcommand> --help`. For the command map and workflows, load `references/commands.md`.

For natural-language cross-machine requests, load `references/delegation.md`. Use `pih delegate resolve/start/status/wait/cancel --json`; do not scan raw Teams registry messages.

## Disruptive Actions

Some operations replace the helper process. Do not run these inline from an active Pi turn.

For Teams helper lifecycle work, do not restart, update, kill, replace, or background the helper from a child Pi turn. Tell the user to send `helper restart now` after upgrades or `helper update now` / `helper update prerelease` for release updates.

For auth prompts and skill pushes, direct the user to run the local `pih ...` command in their terminal unless the helper explicitly provides a safe Teams command.
