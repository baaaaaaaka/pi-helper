# pih Command Reference

`pih` is the short command installed next to `pi-helper`. Both invoke the same binary. Prefer `pih` in user-facing examples. In Teams turns use the supplied stable installation entry even if `pih` is on PATH: `"$PIH_CLI_PATH"` in POSIX shells, or `& $env:PIH_CLI_PATH` in PowerShell. The entry selects its installation's current confirmed runtime. Do not run an immutable version-directory binary directly or switch to a different installation when the supplied entry fails.

The same supplied entry works when `pih` is not visible in the current process PATH.

## General Checks

- `pih --version`: print the installed helper version.
- `pih --help`: show top-level commands.
- `pih <command> --help`: verify current flags before changing configuration.
- `type pih`, `command -v pih`, and `echo $PATH`: diagnose shell alias/PATH differences.

## Pi Launching

- `pih`: open the local Pi history TUI.
- `pih tui`: open the local Pi session browser. Press `Ctrl+K` to open the skills menu.
- `pih run [profile] -- <cmd args...>`: run a command through the selected proxy profile and helper runtime handling.
- `pih run -- pi`: launch Pi through the selected proxy profile.
- `pih init`: create or repair local proxy configuration interactively; when `~/.ssh/config` contains concrete `Host` entries, it can reuse and validate one before falling back to manual SSH host details.

## Models

Use `/model` in Pi to select an available model. In Teams, send `model` in the control chat to list models and `helper model use <model> [effort]` in a work chat to switch that session.

## Proxy Profiles

Proxy profiles are SSH/network profiles for reaching another machine.

- `pih proxy`: manage local proxy profile configuration.
- `pih proxy list`: list saved instances for the selected profile and show their health.
- `pih proxy stop <instance>`: stop a saved proxy instance.
- `pih proxy start <profile>`: start or reuse a proxy instance.
- `pih proxy prune`: remove dead records, preserving live processes (including recovering backends), startup leases and durable recovery blocks.
- `pih proxy reset` or `pih proxy clear`: clear saved proxy profiles, preference, and known instances, then attempt to stop known proxy daemons so the next launch asks whether to configure proxy mode again.
- `pih proxy doctor`: diagnose local proxy dependencies and configuration.

Use `pih proxy` only when the user is asking about SSH/network routing.

## Teams Helper

- `pih teams setup`: local setup checklist (no network).
- `pih teams auth config --tenant-id <tenant-id> --read-client-id <read-id> --client-id <write-id>`: save the tenant and optional separate read and full client IDs. The read ID defaults to the full ID.
- `pih teams auth read` and `pih teams auth full`: sign in with Microsoft device codes in a foreground terminal. Read tokens handle idempotent Graph reads; full tokens handle writes. Use one login when both IDs match. Add `--force` for a fresh login.
- `pih teams auth read-status` and `pih teams auth full-status`: show local cache state and expiry without printing tokens. `status` remains an alias for `full-status`.
- `pih teams auth read-logout` and `pih teams auth full-logout`: remove the matching local token cache. `logout` remains an alias for `full-logout`.
- `pih teams run`: start the helper. Where supported it installs and starts the background service, which keeps the helper running after terminal close; the helper creates this machine's control chat when it first starts. `--once` polls once in the foreground, finishes the work that brings in (and any kept command-line request) and exits; `--interval` sets the polling interval.
- `pih teams status`: show the helper store, owner, control chat, sessions and queues. When the helper is stopped on all machines, the first line says by whom and how to start it again.
- `pih teams stop`: stop the helper on all machines that share this state directory until `pih teams start` (it creates the kill-switch file `DISABLED` next to the store; the running helper stops at its next heartbeat and standbys and services stay idle). `shutdown` in the Teams control chat does the same.
- `pih teams start`: start it again after `pih teams stop`; it starts this machine's installed service when that is not running, otherwise it says which helper picks up.
- `pih teams doctor`: run local diagnostics. Add `--live` to check Microsoft Graph sign-in and read access.
- `pih teams control`: print this machine's control chat from the local store.
- `pih teams control --recreate --yes`: create a fresh control chat and move the helper to it; the old chat gets an @mentioned link to the new one and is kept. Like the other commands below, the running helper carries it out; when no helper runs the request is kept until it starts (`pih teams run --once` runs it now).
- `pih teams chat recreate <session|pi-session-id|teams-chat-id> --yes [--history full] [--activate]`: create a fresh work chat for an existing session and move the session there; `--history full` publishes the whole local transcript into the new chat first, `--activate` also reactivates a held session. The old chat gets a link and is kept.
- `pih teams chat publish-history <session> --full --yes [--force]`: publish what the session's Teams chat is missing of its local Pi transcript; `--force` replays the whole transcript once more.
- `pih teams send-file <path> --session <session>` (or `--chat-id <chat> --yes`): upload a file and send it as an attachment in a work chat. Relative paths are read from the Teams outbound root; other paths need `--allow-local-path`. `--message` sends a note before it.
- `pih teams path status [--show-path]`: resolve the effective Teams Pi PATH; the full value stays redacted unless explicitly requested.
- `pih teams path mode account-default|explicit`: select the PATH source for future cold starts; `pih teams path explicit <PATH>` saves an explicit PATH, and `pih teams path shell <absolute-path|default>` sets or clears an account-shell override.
- `pih teams service bootstrap`: install or repair the background service/watchdog and start it.
- `pih teams service status`: inspect OS service/task state.
- `pih teams service restart`: restart the helper service from a local terminal; interrupted work is recovered at start and each interrupted request gets one notice. While the helper is stopped on all machines, `service start` and `service restart` refuse and point to `pih teams start`.
- `pih teams service stop`: stop this machine's service only; a helper on another machine sharing the home may take over. Use `pih teams stop` to stop it everywhere.
- `pih teams service doctor`: diagnose service backend readiness.
- On Linux, service auto mode prefers `systemd --user`; if no user manager is usable, it falls back to `local-supervisor`, which survives terminal close and helper crashes but not machine/container reboot. Enabled or active local-supervisor installs stay sticky to avoid backend flapping; in WSL, the Windows Task backend remains preferred unless local-supervisor is sticky or explicitly selected.
- `pih teams workflow status|enable|disable|test`: configure optional Teams Workflow notification cards; store the webhook URL in a private local file and pass that file path.

From a Teams-launched Pi child turn, do not restart, update, kill, replace, or background the running helper directly. Tell the user to send `helper restart now` after local upgrades or `helper update now` / `helper update prerelease` for release updates.

## Teams Resource Reads

For Graph discussion reads, use `pih teams read <URL|ref> [--before N] [--latest N]`
or channel `--replies`; `pih teams search <query>` locates candidates and
`pih teams fetch <attachment-ref> --output <path>` downloads selected content.
All support `--json`; read/search return cursors for incomplete ranges.
See [Teams reading](teams-read.md) for selection, costs, permissions, and failures.

## Cross-Machine Delegation

Use these from a Pi turn when the user naturally asks another signed-in Teams machine or remote agent to inspect part of the task. Load `references/delegation.md` for the full workflow.

- `pih delegate resolve --query <text> --json`: return a compact action plus the visible registry candidates from the inspected window; add `--source-session <pi-session> --workspace-fingerprint <key>` when available so the result can include a `new_thread_token` and reusable `thread_candidates`. Registry internals stay out of the model prompt.
- `pih delegate start --candidate-token <token> --task-file <path> --json`: create an idempotent delegation request for the selected machine. Add `--new-thread-token <token>` for a fresh remote thread or `--thread-token <token>` to continue a reusable remote thread when `resolve` returned one.
- `pih delegate status --id <delegation-id> --json`: inspect reduced state.
- `pih delegate wait --id <delegation-id> --timeout <duration> --json`: wait for a terminal result or a target-side question without tight polling. Add `--until terminal` to ignore intermediate questions.
- `pih delegate cancel --id <delegation-id> --json`: tombstone an open request.
- `pih delegate claim --id <delegation-id> --machine-id <machine> --worker-instance <worker> --json`: claim an open request from the target machine side; execute only when JSON returns `winning=true` and `should_execute=true`.
- `pih delegate progress --id <delegation-id> --claim-id <claim> --claim-epoch <n> --machine-id <machine> --worker-instance <worker> --body <text> --json`: publish sparse intermediate progress for the winning claim.
- `pih delegate question --id <delegation-id> --claim-id <claim> --claim-epoch <n> --machine-id <machine> --worker-instance <worker> --body <text> --json`: publish one sparse blocker question for the source agent/user.
- `pih delegate result --id <delegation-id> --claim-id <claim> --claim-epoch <n> --machine-id <machine> --worker-instance <worker> --status complete|blocked|reuse_rejected --body <text> --json`: publish the terminal result for the winning claim. Normal target helpers publish `reuse_rejected` automatically when Agent B replies with `PIH_REUSE_REJECTED: <reason>` for a bad reused thread.
- `pih delegate machine publish-once --machine-id <machine> --capability <cap> --json`: publish one machine capability heartbeat to the Teams registry for diagnostics; active `pih teams run` helpers publish and patch their heartbeat automatically.

## Teams Chat Commands

Control chat commands (a leading `helper` is accepted too):

- `new <directory>` or `n <directory>`: start a Pi session in a new work chat.
- `list`: list sessions with their labels (for example `s003`).
- `r <session>`: wake a parked session.
- `park <session>`: stop reading a session's chat until it is woken.
- `park <session> on|off|status`: configure automatic idle parking; all work chats default to on.
- `fork <session>`: copy a session into a new work chat.
- `model`: list the models Pi offers.
- `stats`: requests and token usage of all sessions.
- `skills`: list skill subscriptions (`skills add <url>`, `skills sync`).
- `status`: helper status.
- `restart`: show the safe-restart confirmation; `helper restart now` restarts when the running requests finish (messages sent meanwhile are saved and run once after the restart); `helper restart force` restarts at once (running requests are interrupted and reported once).
- `update now` / `update prerelease`: update the helper (`update status` shows a pending update).
- `pi update now`: update Pi through the pih-managed installation.
- `help`: the command list.

Work chat commands:

- Regular text, files and voice messages: start a task when idle, or add instructions to the active task immediately (steer). Voice is transcribed locally first.
- `helper queue <prompt>`: run a separate task after the current one. Regular messages can still steer while queued tasks wait.
- With the local helper running, create or resume through `pih tui` to share the native backend with Teams. Closing the TUI leaves its task running; updates wait for attached windows to close. Existing independent Pi windows must be closed and reopened to join that backend.
- `helper cancel` / `helper cancel last`: cancel the newest queued request (or the running one when none is queued); `helper cancel queued`, `helper cancel running`, `helper cancel all`, `helper cancel <turn-id>` (`!cancel <turn-id>`). The reply names the cancelled prompt and what is still queued.
- `helper retry`: run the last ignored duplicate request again; `helper retry last` runs the last failed, interrupted, not-started or cancelled request again; `helper retry <turn-id>` (`!retry <turn-id>`) runs that one again. A request is never retried automatically.
- `helper unpause`: resume auto-start after a pause (held requests are not run).
- `helper park`: stop reading this chat until woken.
- `helper park on|off|status`: configure automatic idle parking for this chat. Off survives restarts but does not prevent manual park.
- From a terminal: `pih teams service park <session> on|off|status`. Setting off on a parked chat does not wake it; use `r <session>` from the control chat.
- Direct reads cool through 2s (under 2min), 5s (under 15min), 10s (under 4h), then 30s. Running requests stay at 2s; the control chat stays at 5s. After 48h idle, on permits automatic park, while off continues the cold tier. Activity scans can trigger earlier reads; pacing and backoff still apply.
- `helper status`: session status.
- `helper fork`: copy this session into a new work chat (also while a request runs; the copy stops at the last finished request), then post the new chat's link.
- `helper model`, `helper model list`, `helper model <model> [effort]`, `helper model use <model> [effort]`, `helper model reset`: show or switch this session's model.
- `helper effort <effort>`: switch the session thinking level.
- `helper stats`: requests and token usage of this session.
- `helper skills`: skill subscriptions.
- `helper file <relative-path>` / `!file <relative-path>`: send one file from the Teams outbound root (the bare command shows the root).
- `helper restart`: restart the helper (see `restart` above).
- `helper help`: the command list.

## Skills

- `pih skills install-builtin`: install or repair bundled skills such as this `pih` skill in `$HOME/.agents/skills`.
- `pih skills list`: list git-backed skill subscriptions. Entries marked “managed by cxp” are read-only.
- `pih skills add <github/gitlab/git-url>`: install skills from a git source and keep them updated in the user agents skills directory.
- `pih skills sync [name]`: sync one source, or all sources when no name is given.
- `pih skills doctor [name]`: inspect local skill subscription state.
- `pih skills push [name]`: review and push local skill edits with per-change confirmation.
- `pih skills remove <name>`: remove a git-backed subscription and its managed installed skills.

Built-in skills are installed into `$HOME/.agents/skills`, but they are not git subscriptions and do not appear as remote sources in `pih skills list`.

## History

- `pih history`: inspect local Pi history.
- `pih history tui`: open the history browser directly.

## Upgrades

- `pih upgrade`: upgrade pi-helper from GitHub releases.
- `pih upgrade --version <tag>`: install a specific release.
- `pih upgrade --include-prerelease`: allow latest resolution to include prereleases.

From a Teams child turn, do not self-manage the running helper process. Use control chat update or restart commands for installed helpers.
