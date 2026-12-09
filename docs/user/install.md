# 安装

安装器校验 pih 二进制和运行时归档的 SHA-256，再安装 pih、托管 `pi` 启动器和桥接扩展文件，并更新当前用户的 PATH。交互设置在 pih 配置目录的 `pi/versions/` 下准备托管 Pi。

| 系统 | 安装器当前接受的架构 | 默认安装目录 |
| --- | --- | --- |
| Linux、WSL | x64 | `$XDG_DATA_HOME/pih/bin`，未设置时为 `~/.local/share/pih/bin` |
| macOS | x64、Arm64 | 与 Linux 相同 |
| Windows | x64 | `%LOCALAPPDATA%\pi-helper\bin` |

Pi 需要 Node.js 22.19.0 或更新版本及 npm。Linux x64 在系统 Node 或 npm 不满足要求时可使用 pih 下载的私有 Node。其他系统先准备相应工具。SSH 模式另需 OpenSSH 客户端。

## 选择版本

[项目 README](../../README.zh-CN.md) 提供默认安装命令。安装器默认查询最新稳定版。要指定版本，可设置 `PIH_VERSION`，或传入 `--version`（POSIX）或 `-Version`（Windows）。如果最新稳定版尚不可用，指定已发布的预发行标签，例如 `v0.0.1-rc.1`。

在 Linux、macOS 或 WSL 的终端中运行以下命令，并将示例换成要安装的发行标签。

```sh
curl -fsSL https://raw.githubusercontent.com/baaaaaaaka/pi-helper/HEAD/install.sh | sh -s -- --version v0.0.1-rc.1
```

在 Windows 上，沿用项目 README 中先下载到临时文件的步骤，把执行行改为以下命令。安装器参数放在脚本路径之后。

```powershell
& powershell.exe -NoProfile -ExecutionPolicy RemoteSigned -File $installer -Version v0.0.1-rc.1
```

设置 `PIH_INSTALL_DIR` 可指定安装目录，也可以在 POSIX 上传 `--dir <path>`，在 Windows 上传 `-InstallDir <path>`。

## 完成安装

安装器在交互终端调用 `pih setup`，随后用托管 `pi` 登记桥接扩展。如果看到 `Rerun the installer in a terminal to finish Pi setup.`，在交互终端重跑安装命令。

打开新终端，运行 `pih --version` 和 `pi --version`。若系统选中另一个 Pi 安装，检查 PATH 顺序。[首次运行](first-run.md)

## 卸载

1. 如果安装了本机 Teams 后台服务，先运行 `pih teams service uninstall`。如果另开终端运行了前台 daemon，在该终端结束它。
2. 如果登记过桥接扩展，先用托管 `pi remove <path>` 移除。用安装目录下 `.pih-runtime/pih-bridge` 的绝对路径替换 `<path>`。如果仍要用其他安装的 Pi，可以从 Pi 的 `settings.json` 删除 `selfUpdateCommand` 设置，前提是它仍为 pih 写入的 `["pih","--upgrade-pi","{version}"]`。
3. 从安装目录删除 pih 二进制、托管 `pi` 启动器（Windows 为 `pi.cmd`）和 `.pih-runtime`。在 POSIX 上，清理安装器写入的 pih shell 片段及对应的 shell 启动行。Windows 上，从用户 PATH 移除安装目录，清理指向此安装的 `PIH_EGRESS_DIR`。
4. 若也要删除 pih 专属数据，先备份所需配置，再检查 pih 配置、缓存和状态目录是否仍被其他主机或 profile 使用。Pi 数据目录可独立保留，其中的会话记录也可供其他 Pi 安装读取。[数据位置](../../README.zh-CN.md#数据与隐私)
