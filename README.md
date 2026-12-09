# pi-helper (pih)
Languages: English | [中文](README.zh-CN.md)

pih helps you use the Pi coding agent by installing and configuring Pi, routing it through an SSH proxy, browsing session history in a terminal UI, and controlling Pi from Microsoft Teams. It is written by the same author as [codex-helper](https://github.com/baaaaaaaka/codex-helper). Both tools can run on the same machine and Teams account with separate configuration, session history, and chats.

## Install and set up Pi

On Linux, macOS, or WSL, run this command in a terminal.

```sh
sh -c 'url="https://raw.githubusercontent.com/baaaaaaaka/pi-helper/HEAD/install.sh"; if command -v curl >/dev/null 2>&1; then script=$(curl -fsSL "$url") || exit 1; elif command -v wget >/dev/null 2>&1; then script=$(wget -qO- "$url") || exit 1; else echo "need curl or wget" >&2; exit 1; fi; printf "%s\n" "$script" | sh'
```

On Windows, run the following in PowerShell. It downloads the installer to a temporary file, uses a process-scoped `RemoteSigned` policy, and removes the file when done.

```powershell
$ErrorActionPreference = 'Stop'
$url = 'https://raw.githubusercontent.com/baaaaaaaka/pi-helper/HEAD/install.ps1'
$installer = Join-Path $env:TEMP "pi-helper-install-$([guid]::NewGuid()).ps1"
try {
    Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $installer
    Unblock-File -LiteralPath $installer
    & powershell.exe -NoProfile -ExecutionPolicy RemoteSigned -File $installer
    if ($LASTEXITCODE -ne 0) { throw "Installer exited with code $LASTEXITCODE" }
} finally {
    Remove-Item -LiteralPath $installer -Force -ErrorAction SilentlyContinue
}
```

The installer checks SHA-256 hashes, installs the pih binary and its runtime files, and adds the directory with the managed `pi` launcher to your user PATH. The default is `${XDG_DATA_HOME:-$HOME/.local/share}/pih/bin` on POSIX and `%LOCALAPPDATA%\pi-helper\bin` on Windows. Setup uses Node.js 22.19.0 or later and npm. On Linux x64, including WSL x64, pih can download a private Node.js runtime if needed. Managed Pi versions are installed side by side under `pi/versions/` in the pih configuration directory.

The installer selects the latest stable release by default. To install a specific version or a prerelease, supply its release tag with `--version` on POSIX, `-Version` on Windows, or `PIH_VERSION` on either. If no stable release is available, use a published prerelease tag such as `v0.0.1-rc.1`. [Installation and removal](docs/user/install.md)

To uninstall, remove any installed local Teams service with `pih teams service uninstall`. While the launcher is still available, use `pi remove <absolute-path>` for the registered `.pih-runtime/pih-bridge` package. Then remove the pih binary, managed `pi` launcher, `.pih-runtime`, and the PATH entries added by the installer. You can keep Pi's session history. [Manual removal steps](docs/user/install.md#卸载)

### First run

Interactive installation runs `pih setup`. You can also run it later. Bare `pih` starts setup when the connection choice or the default model is missing.

1. Choose a direct connection or an SSH proxy. For SSH, enter the host, port and user. SSH mode requires OpenSSH.
2. If Pi has no usable models, sign in with Pi or add a provider package. For sign-in through the SSH proxy, follow the prompt to open the link in a browser configured for that proxy.
3. Choose a default model and one of its supported thinking levels. Provider packages can suggest both. Enter `0` to skip setting a default.
4. The recommended configuration step is reserved. The current build has no recommendations to apply, so the prompt is skipped.

Open a new terminal, run `pih --version` and `pi --version`, then run `pi` in your project directory. [First-run guide](docs/user/first-run.md)

## Daily use

| Command | Action |
| --- | --- |
| `pih` or `pih tui` | Browse projects and Pi sessions, search, and preview saved history. |
| `pi` | Start Pi in the current project through the installed launcher. |
| `pih open <session-id>` | Open a saved session through the local daemon. Get the ID from `pih history list`. |
| `pih init` | Create an SSH proxy profile, such as `user@host`. |
| `pih run --` | Start managed Pi with your saved connection settings. |
| `pih run <profile> -- <command> [args...]` | Use that SSH profile for one command. With no profile, `pih run -- <command>` uses the saved connection settings. |

In the history TUI, use Up/Down or `j`/`k` to select, Tab or Left/Right to switch panes, and PgUp/PgDn or Home/End to scroll the preview. Use `/` then Enter to search, `n`/`N` for preview matches, `Ctrl+O` to expand child sessions, `r` to refresh, `?` for the legend, and `q`, Esc, or `Ctrl+C` to quit. The legend shows green `●` for a Teams-started session at work, blue `●` for local or background work, yellow `●` for a session waiting for input, and gray `○` for an idle session linked to Teams. The monochrome equivalents are `T`, `R`, `?`, and `I`.

Press Enter on an existing session to open it in Pi or attach to its running terminal. If the daemon is unavailable, run `pih daemon run` in another terminal. A local Teams service can also provide attachment. One terminal at a time can send keys. Press `Ctrl+Alt+Q` to detach and return to history if you opened the session there. The managed session can continue after you detach. [History TUI](docs/user/history.md) · [SSH proxy](docs/user/proxy.md)

## Provider packages

Add a package with one command. Replace the example URL with the package address.

```sh
pih provider add 'https://example.com/provider/manifest.json'
```

A package can be an HTTP(S) manifest or an HTTPS Git repository with a root `manifest.json`. Use `git+https://` or a `.git` suffix for a Git source. pih shows the origins before verification and can import a key from a local source declared in the manifest or prompt for it without echoing. The key goes into the private `secrets.sqlite` database beside `config.sqlite`. Pi's `models.json` refers to it through `!pih secret get <name>`.

An approved origin fixes the scheme, host, and port. Package fetches and managed provider requests reject redirects. Managed requests can send keys only to the approved origins. Run `pih provider status <provider>` to inspect a package and `pih provider sync <provider>` to refresh it. A sync that needs origins outside the approved set stops before credential verification. [Provider setup](docs/user/first-run.md#使用-provider-包)

## Microsoft Teams

Run `pih teams setup` in a terminal to see the setup checklist and choose a default model and thinking level if needed. For one-step authentication and service setup, run the bootstrap script for your platform. It prompts for Microsoft Entra tenant and Graph client IDs, runs device-code sign-in, checks the token cache, and installs and starts the background service. [Teams setup and bootstrap commands](docs/user/teams-setup.md)

After setup, run `pih teams control` to get the link for `🏠 Pi Control - <machine>`, then open it in Teams. Use the **control chat** to choose projects and create or resume a **work chat**. Each work chat runs tasks in its linked Pi session on the host. Send a regular message to start a task or add instructions to a running task. To run a separate task afterward, use `helper queue <prompt>`.

| Where | Common commands |
| --- | --- |
| Control chat | `projects`, `new <directory>`, `sessions`, `continue <number>`, `status`, `park <session>`, `resume <session>` |
| Work chat | `helper status`, `helper cancel running`, `helper retry last`, `model use <model> [effort]`, `effort list`, `effort set <value>` |

In Teams, send `help` or `help advanced` in the control chat and `helper help` or `helper help advanced` in a work chat. [Teams command reference](docs/user/teams-commands.md)

- **Voice.** Send a voice or video clip to a work chat. The default local transcription backend needs no configuration and prepares its verified assets on first use. Pi receives the transcript. [Voice transcription](docs/user/asr.md)
- **Formulas.** Pi can write TeX inside `<m>…</m>`. Teams shows copyable TeX and adds an image when rendering and upload succeed. [Formula rendering](docs/user/formulas.md)
- **Notifications.** Completed tasks notify the owner with a control-chat mention or an optional Teams Workflow card. [Notification setup](docs/user/teams-setup.md#通知)
- **Shared home.** With the same Teams account, profile and state directory, one host owns the Teams bridge at a time. A standby can take over. Pi session write locks are separate. To attach to a session hosted on another machine, connect to that machine first. [Shared-home behavior](docs/user/shared-home.md)
- **Stop and resume.** `pih teams stop` or `shutdown` in the control chat writes a shared `DISABLED` switch for that Teams state. `pih teams start` clears it. To stop just the local service, use `pih teams service stop`.

## Update pih and Pi

Run `pih upgrade` for the latest stable pih release. Use `pih upgrade --include-prerelease` to include prereleases or `pih upgrade --version <tag>` to select a release. In the Teams control chat, use `helper update now` or `helper update prerelease`. A local pih upgrade takes effect for new CLI invocations. To load it into the running Teams service, send `helper restart now` from the control chat.

Run `pi update` to update managed Pi. With the installed `selfUpdateCommand` setting, Pi delegates to the same updater as `pih --upgrade-pi [version]`. In Teams, `pi update now` waits for active work before invoking that updater. New Pi processes use the selected version. Existing processes can finish on their original version. [Upgrade guide](docs/user/upgrade.md)

## Data and privacy

| Data | Default location |
| --- | --- |
| Pi settings, login and session transcripts | `~/.pi/agent`, with JSONL transcripts under `sessions/`. Override with `PI_CODING_AGENT_DIR`. |
| pih config, provider secrets and managed Pi | OS user config directory under `pih/`. On Linux this is usually `~/.config/pih/`. |
| Teams state and tokens | `teams/` under the pih state directory. The Linux default is `~/.local/state/pih`. macOS and Windows use `pih/state` under the OS user config directory. `PIH_STATE_DIR` overrides the state directory. |

Routine diagnostics omit message bodies and credentials. Pi history and the Teams service's message queues can contain conversation content. The bridge accepts control-chat input and helper commands from the signed-in owner only. In a group work chat, other members can send tasks with `@pi <prompt>`.

## Troubleshooting

Run `pih doctor` to check the config path, proxy mode, Pi agent directory and managed version. Use `pih teams status` and `pih teams service status` for bridge state, and `pih teams doctor --live` to check Graph access. In a fresh shell, check PATH if `pih` is missing or `pi` resolves to another installation. Run `pih setup` for missing Pi credentials and `pih proxy doctor` for SSH problems.

Foreground diagnostics go to stderr. On systemd use `journalctl --user -u pih-teams.service`. The Linux local supervisor writes `pih/service/local-supervisor.log` under the OS user cache directory. [Troubleshooting guide](docs/user/troubleshooting.md)

## Platform support

| Platform | Installer | Node.js | Background Teams service | Native terminal attachment |
| --- | --- | --- | --- | --- |
| Linux | x64 | System or private | systemd user service or local supervisor | Yes |
| WSL | x64 | System or private | Windows Scheduled Task or local supervisor | Yes |
| macOS | x64, Arm64 | System | launchd user agent | Yes |
| Windows | x64 | System | Windows Scheduled Task | Unavailable |

The matrix describes the installers and the runtime features they expose. [All user guides](docs/user/README.md)

## Development and tests

Use Go 1.25 or later. Run `./scripts/check.sh` for static checks, and `go test -race -count=1 ./<package>/...` for the packages you change. Run real-process E2E with `./scripts/e2e-container.sh <scratch-dir>` in a disposable offline container. Start performance checks on Linux with `go test -race -short -count=1 ./e2e/perf/...`. [E2E scenarios](e2e/scenarios/README.md) · [Installer tests](e2e/install/README.md) · [Performance tests](e2e/perf/README.md) · [Fixture tools](tools/bench/README.md)

## License

pih is released under the [MIT License](LICENSE). The Noto Serif SC font used for formula rendering retains its own license. [Font license](internal/channel/teams/mathjs/fonts/NotoSerifSC-LICENSE.txt)
