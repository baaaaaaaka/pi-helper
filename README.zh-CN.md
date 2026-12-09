# pi-helper（pih）
Languages: [English](README.md) | 中文

pih 是 Pi 编码 agent 的助手，可以安装和配置 Pi、让 Pi 使用 SSH 代理、在终端界面中浏览会话历史，以及通过 Microsoft Teams 控制 Pi。pih 与 [codex-helper](https://github.com/baaaaaaaka/codex-helper) 由同一作者开发。两者可以在同一台机器和同一个 Teams 账号下运行，各自使用独立的配置、会话历史和聊天。

## 安装和设置 Pi

在 Linux、macOS 或 WSL 的终端中运行以下命令。

```sh
sh -c 'url="https://raw.githubusercontent.com/baaaaaaaka/pi-helper/HEAD/install.sh"; if command -v curl >/dev/null 2>&1; then script=$(curl -fsSL "$url") || exit 1; elif command -v wget >/dev/null 2>&1; then script=$(wget -qO- "$url") || exit 1; else echo "need curl or wget" >&2; exit 1; fi; printf "%s\n" "$script" | sh'
```

在 Windows 上用 PowerShell 运行以下命令。命令先将安装器下载到临时文件，再用仅作用于子进程的 `RemoteSigned` 策略执行，结束后删除该文件。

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

安装器校验 SHA-256 哈希，安装 pih 二进制和运行时文件，再将托管 `pi` 启动器所在目录加入用户 PATH。POSIX 的默认目录是 `${XDG_DATA_HOME:-$HOME/.local/share}/pih/bin`，Windows 为 `%LOCALAPPDATA%\pi-helper\bin`。设置需要 Node.js 22.19.0 或更新版本及 npm。在 Linux x64（含 WSL x64）上，pih 可按需下载私有 Node.js。托管 Pi 的各版本分别安装在 pih 配置目录下的 `pi/versions/` 中。

安装器默认选择最新稳定版。要安装指定版本或预发行版，在 POSIX 上用 `--version` 传入发行标签，在 Windows 上用 `-Version`，也可在两种平台都用 `PIH_VERSION`。如果还没有可用的稳定版，可指定已发布的预发行标签，如 `v0.0.1-rc.1`。[安装和卸载](docs/user/install.md)

卸载时，如果安装了本机 Teams 服务，先运行 `pih teams service uninstall`。趁启动器仍可用，用 `pi remove <absolute-path>` 移除已登记的 `.pih-runtime/pih-bridge` 包。然后删除 pih 二进制、托管 `pi` 启动器、`.pih-runtime` 和安装器添加的 PATH 条目。Pi 会话历史可以保留。[手动卸载步骤](docs/user/install.md#卸载)

### 首次运行

交互安装会运行 `pih setup`，也可稍后手动运行。如果缺少连接选择或默认模型，直接运行 `pih` 会进入设置。

1. 选择直连或 SSH 代理。选择 SSH 时，输入主机、端口和用户。SSH 模式需要 OpenSSH。
2. 如果 Pi 无可用模型，选择用 Pi 登录或添加 provider 包。经 SSH 代理登录时，按提示在配置了该代理的浏览器中打开登录链接。
3. 选择默认模型及该模型支持的思考级别。Provider 包可以同时推荐这两项。输入 `0` 跳过默认设置。
4. 已预留推荐配置步骤。当前版本没有可应用的推荐配置，因此跳过提示。

打开新终端，运行 `pih --version` 和 `pi --version`，然后在项目目录运行 `pi`。[首次运行指南](docs/user/first-run.md)

## 日常使用

| 命令 | 操作 |
| --- | --- |
| `pih` 或 `pih tui` | 浏览项目和 Pi 会话，搜索及预览已保存的历史。 |
| `pi` | 用已安装的启动器在当前项目中运行 Pi。 |
| `pih open <session-id>` | 通过本机 daemon 打开已保存的会话。用 `pih history list` 查找会话 ID。 |
| `pih init` | 创建 SSH 代理 profile，如 `user@host`。 |
| `pih run --` | 使用已保存的连接设置启动托管 Pi。 |
| `pih run <profile> -- <command> [args...]` | 为一次命令指定 SSH profile。省略 profile 时，`pih run -- <command>` 使用已保存的连接设置。 |

在历史 TUI 中，用上、下方向键或 `j`、`k` 选择，用 Tab 或左、右方向键切换面板，用 PgUp、PgDn、Home 或 End 滚动预览。按 `/` 输入搜索词后按 Enter，用 `n`、`N` 跳转预览中的匹配项。按 `Ctrl+O` 展开或折叠子会话，`r` 刷新，`?` 查看图例，`q`、Esc 或 `Ctrl+C` 退出。绿色 `●` 表示 Teams 发起的会话正在运行，蓝色 `●` 表示本机或后台运行，黄色 `●` 表示等待输入，灰色 `○` 表示会话已关联 Teams 且当前空闲。无色标记依次为 `T`、`R`、`?` 和 `I`。

选中已有会话后按 Enter，可打开会话或接入正在运行的终端。如果 daemon 不可用，在另一个终端运行 `pih daemon run`。运行中的本机 Teams 服务也可以提供接入。同一时刻只有一个终端可以输入。按 `Ctrl+Alt+Q` 断开接入。若从历史 TUI 打开会话，断开后会返回列表。断开后，托管会话可以继续工作。[历史 TUI](docs/user/history.md) · [SSH 代理](docs/user/proxy.md)

## Provider 包

用一条命令添加 provider 包。将示例 URL 换成实际包地址。

```sh
pih provider add 'https://example.com/provider/manifest.json'
```

包可以是 HTTP(S) 清单，也可以是根目录含 `manifest.json` 的 HTTPS Git 仓库。Git 来源用 `git+https://` 开头或以 `.git` 结尾。验证前 pih 会显示目标来源，可从清单指定的本机位置导入密钥，或提示输入且不回显。密钥保存在 `config.sqlite` 旁的私有 `secrets.sqlite` 数据库中。Pi 的 `models.json` 用 `!pih secret get <name>` 引用密钥。

已批准的来源限定协议、主机和端口。包下载和托管 provider 请求会拒绝重定向。托管请求只向已批准的来源发送密钥。用 `pih provider status <provider>` 查看包状态，用 `pih provider sync <provider>` 更新。同步若需要访问批准范围之外的来源，会在验证凭据前停止。[Provider 设置](docs/user/first-run.md#使用-provider-包)

## Microsoft Teams

在终端运行 `pih teams setup`，查看设置清单并在需要时选择默认模型和思考级别。用对应平台的 bootstrap 脚本，可以一次完成登录和服务设置。脚本会询问 Microsoft Entra 租户和 Graph 客户端 ID，执行设备码登录，检查令牌缓存，并安装及启动后台服务。[Teams 设置和 bootstrap 命令](docs/user/teams-setup.md)

配置后用 `pih teams control` 获取 `🏠 Pi Control - <机器>` 的链接，在 Teams 中打开。在**控制聊天**中选项目，并创建或恢复**工作聊天**。每个工作聊天都在主机上的关联 Pi 会话中执行任务。发送普通消息可开始任务，或给运行中的任务补充要求。要安排一个独立任务，用 `helper queue <prompt>`。

| 位置 | 常用命令 |
| --- | --- |
| 控制聊天 | `projects`、`new <directory>`、`sessions`、`continue <number>`、`status`、`park <session>`、`resume <session>` |
| 工作聊天 | `helper status`、`helper cancel running`、`helper retry last`、`model use <model> [effort]`、`effort list`、`effort set <value>` |

在 Teams 控制聊天中发 `help` 或 `help advanced`，在工作聊天中发 `helper help` 或 `helper help advanced`。[Teams 命令参考](docs/user/teams-commands.md)

- **语音。** 在工作聊天发送语音或视频片段。默认本地转写无需配置，首次使用会准备经校验的资产。Pi 收到转写文本。[语音转写](docs/user/asr.md)
- **公式。** Pi 可以用 `<m>…</m>` 标记 TeX。Teams 会显示可复制的 TeX，渲染并上传成功时还会附上图片。[公式渲染](docs/user/formulas.md)
- **通知。** 任务完成时，通过控制聊天中的提及或可选的 Teams Workflow 卡片通知 owner。[通知设置](docs/user/teams-setup.md#通知)
- **共享主目录。** Teams 账号、profile 和状态目录相同时，同一时刻只有一台主机运行 Teams 桥接，待命主机可以接管。Pi 会话独立加写锁。要接入另一台主机托管的会话，先登录那台主机。[共享主目录](docs/user/shared-home.md)
- **停用和恢复。** `pih teams stop` 或控制聊天中的 `shutdown` 会为同一份 Teams 状态写入共享的 `DISABLED` 开关。`pih teams start` 清除此开关。只停止本机服务时用 `pih teams service stop`。

## 更新 pih 和 Pi

用 `pih upgrade` 获取最新稳定版。用 `pih upgrade --include-prerelease` 包含预发行版，或用 `pih upgrade --version <tag>` 选择指定发行版。在 Teams 控制聊天可发 `helper update now` 或 `helper update prerelease`。本地升级在下次启动 CLI 时生效。要让运行中的 Teams 服务加载新版本，在控制聊天发送 `helper restart now`。

运行 `pi update` 更新托管 Pi。使用安装时写入的 `selfUpdateCommand` 设置时，Pi 会调用与 `pih --upgrade-pi [version]` 相同的更新入口。在 Teams 中发送 `pi update now`，会等正在运行的任务完成再调用该入口。新启动的 Pi 进程采用选中的版本，已有进程可以继续用原版本完成任务。[升级指南](docs/user/upgrade.md)

## 数据与隐私

| 数据 | 默认位置 |
| --- | --- |
| Pi 设置、登录和会话记录 | `~/.pi/agent`，会话 JSONL 在 `sessions/` 下。用 `PI_CODING_AGENT_DIR` 覆盖。 |
| pih 配置、provider 密钥和托管 Pi | 系统用户配置目录下的 `pih/`。Linux 通常为 `~/.config/pih/`。 |
| Teams 状态和令牌 | pih 状态目录下的 `teams/`。Linux 默认为 `~/.local/state/pih`。macOS 和 Windows 用系统用户配置目录下的 `pih/state`。用 `PIH_STATE_DIR` 覆盖状态目录。 |

常规诊断日志不记录消息正文和凭据。Pi 会话历史和 Teams 服务的消息队列可能包含会话内容。桥接仅处理已登录 owner 在控制聊天中的输入和发出的 helper 命令。在群组工作聊天里，其他成员可用 `@pi <prompt>` 发送任务。

## 故障排查

用 `pih doctor` 检查配置路径、代理模式、Pi 数据目录和托管版本。用 `pih teams status` 和 `pih teams service status` 查看桥接状态，用 `pih teams doctor --live` 检查 Graph 访问权限。如果找不到 `pih`，或 `pi` 指向另一个安装，在新终端中检查 PATH。缺少 Pi 凭据时运行 `pih setup`，SSH 有问题时运行 `pih proxy doctor`。

前台诊断写到标准错误。systemd 服务用 `journalctl --user -u pih-teams.service` 查看。Linux 本地 supervisor 日志位于系统用户缓存目录下的 `pih/service/local-supervisor.log`。[故障排查指南](docs/user/troubleshooting.md)

## 平台支持

| 平台 | 安装器架构 | Node.js | Teams 后台服务 | 原生终端接入 |
| --- | --- | --- | --- | --- |
| Linux | x64 | 系统或私有 | systemd 用户服务或本地 supervisor | 支持 |
| WSL | x64 | 系统或私有 | Windows 计划任务或本地 supervisor | 支持 |
| macOS | x64、Arm64 | 系统 | launchd 用户代理 | 支持 |
| Windows | x64 | 系统 | Windows 计划任务 | 不可用 |

表中列出安装器支持的平台及其运行时功能。[全部用户指南](docs/user/README.md)

## 开发和测试

使用 Go 1.25 或更新版本。运行 `./scripts/check.sh` 做静态检查，用 `go test -race -count=1 ./<package>/...` 测试修改的包。用 `./scripts/e2e-container.sh <scratch-dir>` 在一次性离线容器里运行真实进程 E2E。在 Linux 上用 `go test -race -short -count=1 ./e2e/perf/...` 运行基础性能检查。[E2E 场景](e2e/scenarios/README.md) · [安装测试](e2e/install/README.md) · [性能测试](e2e/perf/README.md) · [测试数据生成工具](tools/bench/README.md)

## 许可证

pih 以 [MIT 许可证](LICENSE) 发布。公式渲染使用的 Noto Serif SC 字体保留其自身的许可证。[字体许可证](internal/channel/teams/mathjs/fonts/NotoSerifSC-LICENSE.txt)
