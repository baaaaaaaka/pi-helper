# 安装

安装器校验发行版二进制和运行时归档的 SHA-256，再安装 `pih` 和托管 `pi` 的启动器。它更新当前用户的 PATH，无需管理员权限。

| 系统 | 安装器当前接受的架构 | 默认安装目录 |
| --- | --- | --- |
| Linux、WSL | x64 | `$XDG_DATA_HOME/pih/bin`，未设置时为 `~/.local/share/pih/bin` |
| macOS | x64、Arm64 | 与 Linux 相同 |
| Windows | x64 | `%LOCALAPPDATA%\pi-helper\bin` |

Pi 需要 Node.js 22.19.0 或更新版本。Linux x64 在系统 Node 不满足要求时可使用 pih 下载的私有 Node。其他系统先准备满足要求的 Node 和 npm，并确认它们在 PATH 上。SSH 模式另需 OpenSSH 客户端。

## Linux、macOS 和 WSL

```sh
curl -fsSL https://raw.githubusercontent.com/baaaaaaaka/pi-helper/HEAD/install.sh | sh
```

安装器默认使用最新稳定发行版。若需指定版本，将下面的 `vX.Y.Z` 换成发行标签。

```sh
curl -fsSL https://raw.githubusercontent.com/baaaaaaaka/pi-helper/HEAD/install.sh | sh -s -- --version vX.Y.Z
```

## Windows PowerShell

```powershell
$installer = Join-Path $env:TEMP 'pi-helper-install.ps1'
Invoke-WebRequest -ErrorAction Stop -UseBasicParsing -Uri 'https://raw.githubusercontent.com/baaaaaaaka/pi-helper/HEAD/install.ps1' -OutFile $installer
Unblock-File -LiteralPath $installer -ErrorAction Stop
powershell.exe -NoProfile -ExecutionPolicy RemoteSigned -File $installer
```

指定发行版时，在最后一行加 `-Version vX.Y.Z`，并换成发行标签。

## 完成安装

在终端中运行安装器时，它会调用 `pih setup`，随后为托管 Pi 登记桥接扩展。如果只看到 `Rerun the installer in a terminal to finish Pi setup.`，在交互终端重跑安装命令。

打开新终端，运行 `pih --version` 和 `pi --version`。pih 将自己的 `pi` 启动器放在安装目录。若系统仍选中另外安装的 Pi，检查 PATH 顺序。

[首次运行](first-run.md)
